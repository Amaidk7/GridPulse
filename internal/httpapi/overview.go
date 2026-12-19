package httpapi

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// 'online' station ka heartbeat itne second se purana ho to use stale maante hain
// (3 heartbeats x 30s). Frontend mein bhi yahi 90 hai.
const staleAfter = 90 * time.Second

// ---------- GET /api/v1/overview ----------

type OverviewSite struct {
	ID             uuid.UUID  `json:"id"`
	Name           string     `json:"name"`
	LimitKW        float64    `json:"limit_kw"`
	AvailableKW    float64    `json:"available_kw"`
	AllocatedKW    float64    `json:"allocated_kw"`
	ActiveSessions int        `json:"active_sessions"`
	CalculatedAt   *time.Time `json:"calculated_at"`
}

type OverviewDTO struct {
	GeneratedAt       time.Time `json:"generated_at"`
	StaleAfterSeconds int       `json:"stale_after_seconds"`
	Stations          struct {
		Total   int `json:"total"`
		Online  int `json:"online"`
		Offline int `json:"offline"`
		Stale   int `json:"stale"`
	} `json:"stations"`
	Connectors     map[string]int `json:"connectors"`
	ActiveSessions int            `json:"active_sessions"`
	EnergyTodayWh  int64          `json:"energy_today_wh"` // UTC din
	AlertsOpen     struct {
		Critical int `json:"critical"`
		Major    int `json:"major"`
		Warning  int `json:"warning"`
	} `json:"alerts_open"`
	Sites []OverviewSite `json:"sites"`
}

func GetOverview(db *pgxpool.Pool, log *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		fail := func(part string, err error) {
			log.Error("overview query failed", "part", part, "err", err)
			writeProblem(w, http.StatusInternalServerError, "internal_error", "could not load overview")
		}

		o := OverviewDTO{
			GeneratedAt:       time.Now().UTC(),
			StaleAfterSeconds: int(staleAfter.Seconds()),
			Connectors:        map[string]int{},
			Sites:             []OverviewSite{},
		}

		if err := db.QueryRow(ctx, `
			SELECT count(*),
			       count(*) FILTER (WHERE connection_status = 'online'),
			       count(*) FILTER (WHERE connection_status = 'offline'),
			       count(*) FILTER (WHERE connection_status = 'online'
			                          AND (last_seen_at IS NULL OR last_seen_at < now() - make_interval(secs => $1)))
			FROM stations WHERE tenant_id = $2`, staleAfter.Seconds(), scopeTenant(r)).
			Scan(&o.Stations.Total, &o.Stations.Online, &o.Stations.Offline, &o.Stations.Stale); err != nil {
			fail("stations", err)
			return
		}

		rows, err := db.Query(ctx, `SELECT c.status, count(*) FROM connectors c JOIN stations s ON s.id = c.station_id WHERE s.tenant_id = $1 GROUP BY c.status`, scopeTenant(r))
		if err != nil {
			fail("connectors", err)
			return
		}
		for rows.Next() {
			var status string
			var n int
			if err := rows.Scan(&status, &n); err != nil {
				rows.Close()
				fail("connectors scan", err)
				return
			}
			o.Connectors[status] = n
		}
		rows.Close()

		if err := db.QueryRow(ctx, `
			SELECT count(*) FROM charging_sessions WHERE tenant_id = $1 AND status IN ('Started', 'Metering')`, scopeTenant(r)).
			Scan(&o.ActiveSessions); err != nil {
			fail("sessions", err)
			return
		}

		if err := db.QueryRow(ctx, `
			SELECT COALESCE(sum(energy_wh), 0)::bigint FROM charging_sessions
			WHERE status = 'Stopped'
			  AND stopped_at >= date_trunc('day', now() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC' AND tenant_id = $1`, scopeTenant(r)).
			Scan(&o.EnergyTodayWh); err != nil {
			fail("energy", err)
			return
		}

		rows, err = db.Query(ctx, `
			SELECT severity, count(*) FROM fault_alerts WHERE resolved_at IS NULL AND tenant_id = $1 GROUP BY severity`, scopeTenant(r))
		if err != nil {
			fail("alerts", err)
			return
		}
		for rows.Next() {
			var sev string
			var n int
			if err := rows.Scan(&sev, &n); err != nil {
				rows.Close()
				fail("alerts scan", err)
				return
			}
			switch sev {
			case "critical":
				o.AlertsOpen.Critical = n
			case "major":
				o.AlertsOpen.Major = n
			case "warning":
				o.AlertsOpen.Warning = n
			}
		}
		rows.Close()

		rows, err = db.Query(ctx, `
			SELECT s.id, s.name, s.max_power_kw::float8,
			       COALESCE(p.available_w, 0), COALESCE(p.allocated_w, 0),
			       COALESCE(p.active_sessions, 0), p.calculated_at
			FROM sites s LEFT JOIN site_power_snapshots p ON p.site_id = s.id
			WHERE s.tenant_id = $1 ORDER BY s.created_at`, scopeTenant(r))
		if err != nil {
			fail("sites", err)
			return
		}
		for rows.Next() {
			var s OverviewSite
			var availW, allocW int64
			if err := rows.Scan(&s.ID, &s.Name, &s.LimitKW, &availW, &allocW, &s.ActiveSessions, &s.CalculatedAt); err != nil {
				rows.Close()
				fail("sites scan", err)
				return
			}
			s.AvailableKW, s.AllocatedKW = wToKW(availW), wToKW(allocW)
			o.Sites = append(o.Sites, s)
		}
		rows.Close()

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(o)
	}
}

// ---------- GET /api/v1/stations/{code} ----------

type ConnectorDTO struct {
	ConnectorNo     int        `json:"connector_no"`
	Status          string     `json:"status"`
	ErrorCode       string     `json:"error_code"`
	StatusUpdatedAt *time.Time `json:"status_updated_at"`
	MaxPowerKW      float64    `json:"max_power_kw"`
	TransactionID   *int       `json:"transaction_id"`
	PowerKW         *float64   `json:"power_kw"`
	AllocatedKW     *float64   `json:"allocated_kw"`
	Constrained     *bool      `json:"constrained"`
}

type StationDetailDTO struct {
	StationDTO
	SiteName   string         `json:"site_name"`
	Connectors []ConnectorDTO `json:"connectors"`
}

func GetStation(db *pgxpool.Pool, log *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		var d StationDetailDTO
		var stationID uuid.UUID
		err := db.QueryRow(ctx, `
			SELECT st.id, st.station_code, st.vendor, st.model, st.firmware,
			       st.connection_status, st.last_seen_at, si.name
			FROM stations st JOIN sites si ON si.id = st.site_id
			WHERE st.station_code = $1 AND st.tenant_id = $2 ORDER BY st.created_at LIMIT 1`, r.PathValue("code"), scopeTenant(r)).
			Scan(&stationID, &d.Code, &d.Vendor, &d.Model, &d.Firmware,
				&d.ConnectionStatus, &d.LastSeenAt, &d.SiteName)
		if errors.Is(err, pgx.ErrNoRows) {
			writeProblem(w, http.StatusNotFound, "station_not_found", "no station with this code")
			return
		}
		if err != nil {
			log.Error("station lookup failed", "err", err)
			writeProblem(w, http.StatusInternalServerError, "internal_error", "could not load station")
			return
		}

		rows, err := db.Query(ctx, `
			SELECT c.connector_no, c.status, c.error_code, c.status_updated_at, c.max_power_kw::float8,
			       cs.transaction_id,
			       (SELECT (m.value / 1000.0)::float8 FROM meter_samples m
			         WHERE m.session_id = cs.id AND m.measurand = 'Power.Active.Import'
			         ORDER BY m.sampled_at DESC LIMIT 1),
			       (pa.allocated_w / 1000.0)::float8, pa.constrained
			FROM connectors c
			LEFT JOIN charging_sessions cs ON cs.connector_id = c.id AND cs.status IN ('Started', 'Metering')
			LEFT JOIN power_allocations pa ON pa.session_id = cs.id
			WHERE c.station_id = $1
			ORDER BY c.connector_no`, stationID)
		if err != nil {
			log.Error("connectors query failed", "err", err)
			writeProblem(w, http.StatusInternalServerError, "internal_error", "could not load station")
			return
		}
		defer rows.Close()

		d.Connectors = []ConnectorDTO{}
		for rows.Next() {
			var c ConnectorDTO
			if err := rows.Scan(&c.ConnectorNo, &c.Status, &c.ErrorCode, &c.StatusUpdatedAt, &c.MaxPowerKW,
				&c.TransactionID, &c.PowerKW, &c.AllocatedKW, &c.Constrained); err != nil {
				log.Error("connector scan failed", "err", err)
				writeProblem(w, http.StatusInternalServerError, "internal_error", "could not load station")
				return
			}
			d.Connectors = append(d.Connectors, c)
		}
		d.ConnectorCount = len(d.Connectors)

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(d)
	}
}

// ---------- GET /api/v1/sessions/{tx} ----------

type SampleDTO struct {
	SampledAt time.Time `json:"sampled_at"`
	Measurand string    `json:"measurand"`
	Value     float64   `json:"value"`
	Unit      string    `json:"unit"`
	Anomaly   bool      `json:"anomaly"`
}

type SessionDetailDTO struct {
	SessionDTO
	Samples []SampleDTO `json:"samples"`
}

func GetSession(db *pgxpool.Pool, log *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		tx, err := strconv.Atoi(r.PathValue("tx"))
		if err != nil || tx < 1 {
			writeProblem(w, http.StatusBadRequest, "invalid_transaction_id", "transaction id must be a number >= 1")
			return
		}

		var d SessionDetailDTO
		var sessionID uuid.UUID
		err = db.QueryRow(ctx, `
			SELECT cs.id, cs.transaction_id, s.station_code, c.connector_no, cs.status,
			       cs.started_at, cs.stopped_at, cs.start_wh, cs.stop_wh, cs.energy_wh,
			       cs.meter_anomaly, cs.stop_reason
			FROM charging_sessions cs
			JOIN stations s   ON s.id = cs.station_id
			JOIN connectors c ON c.id = cs.connector_id
			WHERE cs.transaction_id = $1 AND cs.tenant_id = $2`, tx, scopeTenant(r)).
			Scan(&sessionID, &d.TransactionID, &d.StationCode, &d.ConnectorNo, &d.Status,
				&d.StartedAt, &d.StoppedAt, &d.StartWh, &d.StopWh, &d.EnergyWh,
				&d.MeterAnomaly, &d.StopReason)
		if errors.Is(err, pgx.ErrNoRows) {
			writeProblem(w, http.StatusNotFound, "session_not_found", "no such transaction")
			return
		}
		if err != nil {
			log.Error("session lookup failed", "err", err)
			writeProblem(w, http.StatusInternalServerError, "internal_error", "could not load session")
			return
		}

		rows, err := db.Query(ctx, `
			SELECT sampled_at, measurand, value::float8, unit, anomaly
			FROM meter_samples
			WHERE session_id = $1
			  AND measurand IN ('Power.Active.Import', 'Energy.Active.Import.Register')
			ORDER BY sampled_at
			LIMIT 1000`, sessionID)
		if err != nil {
			log.Error("samples query failed", "err", err)
			writeProblem(w, http.StatusInternalServerError, "internal_error", "could not load session")
			return
		}
		defer rows.Close()

		d.Samples = []SampleDTO{}
		for rows.Next() {
			var s SampleDTO
			if err := rows.Scan(&s.SampledAt, &s.Measurand, &s.Value, &s.Unit, &s.Anomaly); err != nil {
				log.Error("sample scan failed", "err", err)
				writeProblem(w, http.StatusInternalServerError, "internal_error", "could not load session")
				return
			}
			d.Samples = append(d.Samples, s)
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(d)
	}
}
