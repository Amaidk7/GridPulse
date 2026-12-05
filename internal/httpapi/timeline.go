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

type TimelineEvent struct {
	At     time.Time `json:"at"`
	Source string    `json:"source"`
	Type   string    `json:"type"`
	Detail string    `json:"detail"`
}

const timelineQuery = `
WITH st AS (
    SELECT id FROM stations WHERE station_code = $1 ORDER BY created_at LIMIT 1
)
SELECT ts, source, type, detail FROM (
    SELECT e.occurred_at AS ts, 'connection'::text AS source, e.event AS type,
           ('generation ' || e.generation ||
            CASE WHEN e.reason <> '' THEN ': ' || e.reason ELSE '' END) AS detail
    FROM connection_events e JOIN st ON st.id = e.station_id
  UNION ALL
    SELECT h.occurred_at, 'connector', 'status_changed',
           'connector ' || c.connector_no || ': ' || h.old_status || ' -> ' || h.new_status ||
           ' (' || h.error_code || ')'
    FROM connector_status_history h
    JOIN connectors c ON c.id = h.connector_id
    JOIN st ON st.id = h.station_id
  UNION ALL
    SELECT a.opened_at, 'alert', 'alert_opened', a.severity || ' ' || a.code || ': ' || a.message
    FROM fault_alerts a JOIN st ON st.id = a.station_id
  UNION ALL
    SELECT a.resolved_at, 'alert', 'alert_resolved', a.code
    FROM fault_alerts a JOIN st ON st.id = a.station_id
    WHERE a.resolved_at IS NOT NULL
  UNION ALL
    SELECT cm.created_at, 'command', 'command_requested',
           cm.command_type || ' by ' || cm.requested_by || ' (' || cm.id || ')'
    FROM commands cm JOIN st ON st.id = cm.station_id
  UNION ALL
    SELECT cm.finished_at, 'command', 'command_' || cm.status,
           cm.command_type || ' (' || cm.id || ')' || COALESCE(': ' || cm.error, '')
    FROM commands cm JOIN st ON st.id = cm.station_id
    WHERE cm.finished_at IS NOT NULL
  UNION ALL
    SELECT cs.started_at, 'session', 'session_started',
           'transaction ' || cs.transaction_id || ' on connector ' || c.connector_no
    FROM charging_sessions cs
    JOIN connectors c ON c.id = cs.connector_id
    JOIN st ON st.id = cs.station_id
  UNION ALL
    SELECT cs.stopped_at, 'session', 'session_stopped',
           'transaction ' || cs.transaction_id || ' (' || COALESCE(cs.stop_reason, '') || ', ' ||
           COALESCE(cs.energy_wh::text, 'n/a') || ' Wh)'
    FROM charging_sessions cs JOIN st ON st.id = cs.station_id
    WHERE cs.stopped_at IS NOT NULL
) t
ORDER BY ts DESC
LIMIT $2`

// StationEvents: GET /api/v1/stations/{code}/events?limit=100
func StationEvents(db *pgxpool.Pool, log *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		code := r.PathValue("code")

		limit := 100
		if v := r.URL.Query().Get("limit"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 500 {
				writeProblem(w, http.StatusBadRequest, "invalid_limit", "limit must be between 1 and 500")
				return
			}
			limit = n
		}

		var id uuid.UUID
		err := db.QueryRow(ctx, `SELECT id FROM stations WHERE station_code = $1 ORDER BY created_at LIMIT 1`, code).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			writeProblem(w, http.StatusNotFound, "station_not_found", "no station with this code")
			return
		}
		if err != nil {
			log.Error("station lookup failed", "err", err)
			writeProblem(w, http.StatusInternalServerError, "internal_error", "could not load timeline")
			return
		}

		rows, err := db.Query(ctx, timelineQuery, code, limit)
		if err != nil {
			log.Error("timeline query failed", "err", err)
			writeProblem(w, http.StatusInternalServerError, "internal_error", "could not load timeline")
			return
		}
		defer rows.Close()

		items := []TimelineEvent{}
		for rows.Next() {
			var e TimelineEvent
			if err := rows.Scan(&e.At, &e.Source, &e.Type, &e.Detail); err != nil {
				log.Error("timeline scan failed", "err", err)
				writeProblem(w, http.StatusInternalServerError, "internal_error", "could not load timeline")
				return
			}
			items = append(items, e)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(items)
	}
}