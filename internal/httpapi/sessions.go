package httpapi

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type SessionDTO struct {
	TransactionID int        `json:"transaction_id"`
	StationCode   string     `json:"station_code"`
	ConnectorNo   int        `json:"connector_no"`
	Status        string     `json:"status"`
	StartedAt     time.Time  `json:"started_at"`
	StoppedAt     *time.Time `json:"stopped_at"`
	StartWh       int        `json:"start_wh"`
	StopWh        *int       `json:"stop_wh"`
	EnergyWh      *int       `json:"energy_wh"`
	MeterAnomaly  bool       `json:"meter_anomaly"`
	StopReason    *string    `json:"stop_reason"`
}

// ListSessions: GET /api/v1/sessions?status=Stopped  (status optional hai)
func ListSessions(db *pgxpool.Pool, log *slog.Logger) http.HandlerFunc {
	const query = `
		SELECT cs.transaction_id, s.station_code, c.connector_no, cs.status,
		       cs.started_at, cs.stopped_at, cs.start_wh, cs.stop_wh,
		       cs.energy_wh, cs.meter_anomaly, cs.stop_reason
		FROM charging_sessions cs
		JOIN stations s   ON s.id = cs.station_id
		JOIN connectors c ON c.id = cs.connector_id
		WHERE ($1::text = '' OR cs.status = $1::text) AND cs.tenant_id = $2
		ORDER BY cs.started_at DESC
		LIMIT 100`

	return func(w http.ResponseWriter, r *http.Request) {
		rows, err := db.Query(r.Context(), query, r.URL.Query().Get("status"), scopeTenant(r))
		if err != nil {
			log.Error("list sessions failed", "err", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		defer rows.Close()

		items := []SessionDTO{}
		for rows.Next() {
			var s SessionDTO
			if err := rows.Scan(&s.TransactionID, &s.StationCode, &s.ConnectorNo, &s.Status,
				&s.StartedAt, &s.StoppedAt, &s.StartWh, &s.StopWh,
				&s.EnergyWh, &s.MeterAnomaly, &s.StopReason); err != nil {
				log.Error("scan failed", "err", err)
				http.Error(w, "internal error", http.StatusInternalServerError)
				return
			}
			items = append(items, s)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(items)
	}
}
