package httpapi

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type StationDTO struct {
	Code             string     `json:"station_code"`
	Vendor           *string    `json:"vendor"`
	Model            *string    `json:"model"`
	Firmware         *string    `json:"firmware"`
	ConnectionStatus string     `json:"connection_status"`
	LastSeenAt       *time.Time `json:"last_seen_at"`
	ConnectorCount   int        `json:"connector_count"`
}

func ListStations(db *pgxpool.Pool, log *slog.Logger) http.HandlerFunc {
	const query = `
		SELECT s.station_code, s.vendor, s.model, s.firmware,
		       s.connection_status, s.last_seen_at, COUNT(c.id)
		FROM stations s
		LEFT JOIN connectors c ON c.station_id = s.id
		WHERE s.tenant_id = $1 GROUP BY s.id
		ORDER BY s.station_code`

	return func(w http.ResponseWriter, r *http.Request) {
		rows, err := db.Query(r.Context(), query, scopeTenant(r))
		if err != nil {
			log.Error("list stations failed", "err", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		defer rows.Close()

		items := []StationDTO{}
		for rows.Next() {
			var s StationDTO
			if err := rows.Scan(&s.Code, &s.Vendor, &s.Model, &s.Firmware,
				&s.ConnectionStatus, &s.LastSeenAt, &s.ConnectorCount); err != nil {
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
