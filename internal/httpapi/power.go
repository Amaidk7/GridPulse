package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func wToKW(w int64) float64 { return float64(w) / 1000 }

// ---------- GET /api/v1/sites ----------

type SiteDTO struct {
	ID         uuid.UUID `json:"id"`
	Name       string    `json:"name"`
	MaxPowerKW float64   `json:"max_power_kw"`
	Timezone   string    `json:"timezone"`
}

func ListSites(db *pgxpool.Pool, log *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rows, err := db.Query(r.Context(),
			`SELECT id, name, max_power_kw::float8, timezone FROM sites WHERE tenant_id = $1 ORDER BY created_at`, scopeTenant(r))
		if err != nil {
			log.Error("list sites failed", "err", err)
			writeProblem(w, http.StatusInternalServerError, "internal_error", "could not list sites")
			return
		}
		defer rows.Close()
		items := []SiteDTO{}
		for rows.Next() {
			var s SiteDTO
			if err := rows.Scan(&s.ID, &s.Name, &s.MaxPowerKW, &s.Timezone); err != nil {
				log.Error("scan failed", "err", err)
				writeProblem(w, http.StatusInternalServerError, "internal_error", "could not list sites")
				return
			}
			items = append(items, s)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(items)
	}
}

// ---------- GET /api/v1/sites/{id}/power ----------

type PowerAllocationDTO struct {
	TransactionID int      `json:"transaction_id"`
	StationCode   string   `json:"station_code"`
	ConnectorNo   int      `json:"connector_no"`
	RequestedKW   float64  `json:"requested_kw"`
	AllocatedKW   float64  `json:"allocated_kw"`
	Constrained   bool     `json:"constrained"`
	Reason        string   `json:"reason"`
	ProfileSentKW *float64 `json:"profile_sent_kw"`
	ProfileStatus *string  `json:"profile_command_status"`
}

type PowerDTO struct {
	SiteID              uuid.UUID            `json:"site_id"`
	SiteName            string               `json:"site_name"`
	Policy              string               `json:"policy"`
	LimitKW             float64              `json:"limit_kw"`
	NonEVLoadKW         float64              `json:"non_ev_load_kw"`
	AvailableKW         float64              `json:"available_kw"`
	AllocatedKW         float64              `json:"allocated_kw"`
	HeadroomKW          float64              `json:"headroom_kw"`
	ActiveSessions      int                  `json:"active_sessions"`
	ConstrainedSessions int                  `json:"constrained_sessions"`
	CalculatedAt        *time.Time           `json:"calculated_at"` // null = worker ne abhi tak evaluate nahi kiya
	Allocations         []PowerAllocationDTO `json:"allocations"`
}

func GetSitePower(db *pgxpool.Pool, log *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		id, err := uuid.Parse(r.PathValue("id"))
		if err != nil {
			writeProblem(w, http.StatusBadRequest, "invalid_id", "site id must be a UUID")
			return
		}

		out := PowerDTO{SiteID: id, Allocations: []PowerAllocationDTO{}}
		err = db.QueryRow(ctx, `
			SELECT s.name, s.max_power_kw::float8, COALESCE(p.policy, 'equal_share'),
			       COALESCE(p.non_ev_load_kw, 0)::float8
			FROM sites s LEFT JOIN site_power_policies p ON p.site_id = s.id
			WHERE s.id = $1 AND s.tenant_id = $2`, id, scopeTenant(r)).Scan(&out.SiteName, &out.LimitKW, &out.Policy, &out.NonEVLoadKW)
		if errors.Is(err, pgx.ErrNoRows) {
			writeProblem(w, http.StatusNotFound, "site_not_found", "no such site")
			return
		}
		if err != nil {
			log.Error("site lookup failed", "err", err)
			writeProblem(w, http.StatusInternalServerError, "internal_error", "could not load site power")
			return
		}

		var availW, allocW int64
		var at time.Time
		err = db.QueryRow(ctx, `
			SELECT available_w, allocated_w, active_sessions, constrained_sessions, calculated_at
			FROM site_power_snapshots WHERE site_id = $1`, id).
			Scan(&availW, &allocW, &out.ActiveSessions, &out.ConstrainedSessions, &at)
		switch {
		case err == nil:
			out.AvailableKW, out.AllocatedKW = wToKW(availW), wToKW(allocW)
			out.HeadroomKW = wToKW(availW - allocW)
			out.CalculatedAt = &at
		case errors.Is(err, pgx.ErrNoRows):
			// snapshot abhi nahi bana
		default:
			log.Error("snapshot lookup failed", "err", err)
			writeProblem(w, http.StatusInternalServerError, "internal_error", "could not load site power")
			return
		}

		rows, err := db.Query(ctx, `
			SELECT cs.transaction_id, st.station_code, c.connector_no, pa.requested_w, pa.allocated_w,
			       pa.constrained, pa.reason, pa.profile_sent_w, cmd.status
			FROM power_allocations pa
			JOIN charging_sessions cs ON cs.id = pa.session_id
			JOIN stations st          ON st.id = cs.station_id
			JOIN connectors c         ON c.id = cs.connector_id
			LEFT JOIN commands cmd    ON cmd.id = pa.profile_command_id
			WHERE pa.site_id = $1
			ORDER BY st.station_code, c.connector_no`, id)
		if err != nil {
			log.Error("allocations query failed", "err", err)
			writeProblem(w, http.StatusInternalServerError, "internal_error", "could not load site power")
			return
		}
		defer rows.Close()
		for rows.Next() {
			var a PowerAllocationDTO
			var reqW, gotW int64
			var sentW *int64
			if err := rows.Scan(&a.TransactionID, &a.StationCode, &a.ConnectorNo, &reqW, &gotW,
				&a.Constrained, &a.Reason, &sentW, &a.ProfileStatus); err != nil {
				log.Error("scan failed", "err", err)
				writeProblem(w, http.StatusInternalServerError, "internal_error", "could not load site power")
				return
			}
			a.RequestedKW, a.AllocatedKW = wToKW(reqW), wToKW(gotW)
			if sentW != nil {
				kw := wToKW(*sentW)
				a.ProfileSentKW = &kw
			}
			out.Allocations = append(out.Allocations, a)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	}
}

// ---------- PUT /api/v1/sites/{id}/power-policy ----------

type policyRequest struct {
	Policy         *string  `json:"policy"`
	SiteLimitKW    *float64 `json:"site_limit_kw"`
	NonEVLoadKW    *float64 `json:"non_ev_load_kw"`
	MinChargeKW    *float64 `json:"min_charge_kw"`
	VehicleLimitKW *float64 `json:"vehicle_limit_kw"`
	UpdatedBy      string   `json:"updated_by"`
}

type validationError struct{ code, detail string }

func (e validationError) Error() string { return e.code + ": " + e.detail }

// PutPowerPolicy: jo fields body mein hain sirf wahi badalte hain, baaki jaise the waise.
// Worker agle 5 second mein naya allocation nikaal ke profiles bhej dega.
func PutPowerPolicy(db *pgxpool.Pool, log *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		id, err := uuid.Parse(r.PathValue("id"))
		if err != nil {
			writeProblem(w, http.StatusBadRequest, "invalid_id", "site id must be a UUID")
			return
		}
		var req policyRequest
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			writeProblem(w, http.StatusBadRequest, "invalid_body", "body must be valid JSON with known fields only")
			return
		}
		by := strings.TrimSpace(scopeEmail(r))
		if by == "" {
			by = "operator"
		}
		if len(by) > 100 {
			writeProblem(w, http.StatusUnprocessableEntity, "field_too_long", "updated_by max 100 characters")
			return
		}

		var out map[string]any
		err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
			var e error
			out, e = applyPolicy(ctx, tx, id, scopeTenant(r), req, by)
			return e
		})
		var ve validationError
		switch {
		case errors.As(err, &ve):
			status := http.StatusUnprocessableEntity
			if ve.code == "site_not_found" {
				status = http.StatusNotFound
			}
			writeProblem(w, status, ve.code, ve.detail)
			return
		case err != nil:
			log.Error("update power policy failed", "err", err)
			writeProblem(w, http.StatusInternalServerError, "internal_error", "could not update policy")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	}
}

func applyPolicy(ctx context.Context, tx pgx.Tx, id, scope uuid.UUID, req policyRequest, by string) (map[string]any, error) {
	if _, err := tx.Exec(ctx,
		`INSERT INTO site_power_policies (site_id) SELECT id FROM sites WHERE id = $1 AND tenant_id = $2 ON CONFLICT DO NOTHING`, id, scope); err != nil {
		return nil, err
	}

	var tenantID uuid.UUID
	var policy string
	var limit, nonEV, minKW, vehicle float64
	err := tx.QueryRow(ctx, `
		SELECT s.tenant_id, p.policy, s.max_power_kw::float8, p.non_ev_load_kw::float8,
		       p.min_charge_kw::float8, p.vehicle_limit_kw::float8
		FROM sites s JOIN site_power_policies p ON p.site_id = s.id
		WHERE s.id = $1
		AND s.tenant_id = $2 FOR UPDATE OF s, p`, id, scope).Scan(&tenantID, &policy, &limit, &nonEV, &minKW, &vehicle)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, validationError{"site_not_found", "no such site"}
	}
	if err != nil {
		return nil, err
	}

	if req.Policy != nil {
		policy = *req.Policy
	}
	if req.SiteLimitKW != nil {
		limit = *req.SiteLimitKW
	}
	if req.NonEVLoadKW != nil {
		nonEV = *req.NonEVLoadKW
	}
	if req.MinChargeKW != nil {
		minKW = *req.MinChargeKW
	}
	if req.VehicleLimitKW != nil {
		vehicle = *req.VehicleLimitKW
	}

	switch {
	case policy != "equal_share" && policy != "priority":
		return nil, validationError{"invalid_policy", "policy must be equal_share or priority"}
	case limit <= 0 || limit > 10000:
		return nil, validationError{"invalid_site_limit", "site_limit_kw must be > 0 and <= 10000"}
	case nonEV < 0 || nonEV > limit:
		return nil, validationError{"invalid_non_ev_load", "non_ev_load_kw must be between 0 and the site limit"}
	case vehicle <= 0 || vehicle > 1000:
		return nil, validationError{"invalid_vehicle_limit", "vehicle_limit_kw must be > 0 and <= 1000"}
	case minKW < 0 || minKW > vehicle:
		return nil, validationError{"invalid_min_charge", "min_charge_kw must be between 0 and vehicle_limit_kw"}
	}

	if _, err := tx.Exec(ctx, `UPDATE sites SET max_power_kw = $2 WHERE id = $1`, id, limit); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE site_power_policies
		SET policy = $2, non_ev_load_kw = $3, min_charge_kw = $4, vehicle_limit_kw = $5,
		    updated_at = now(), updated_by = $6
		WHERE site_id = $1`, id, policy, nonEV, minKW, vehicle, by); err != nil {
		return nil, err
	}

	out := map[string]any{
		"site_id": id, "policy": policy, "site_limit_kw": limit, "non_ev_load_kw": nonEV,
		"min_charge_kw": minKW, "vehicle_limit_kw": vehicle, "updated_by": by,
	}
	meta, _ := json.Marshal(out)
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_logs (tenant_id, actor_id, action, resource_type, resource_id, metadata)
		VALUES ($1, $2, 'power_policy.update', 'site', $3, $4)`, tenantID, by, id.String(), meta); err != nil {
		return nil, err
	}
	return out, nil
}
