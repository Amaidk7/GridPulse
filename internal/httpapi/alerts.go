package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type AlertDTO struct {
	ID             uuid.UUID  `json:"id"`
	StationCode    string     `json:"station_code"`
	ConnectorNo    *int       `json:"connector_no"`
	Kind           string     `json:"kind"`
	Code           string     `json:"code"`
	Severity       string     `json:"severity"`
	Message        string     `json:"message"`
	Occurrences    int        `json:"occurrences"`
	OpenedAt       time.Time  `json:"opened_at"`
	LastOccurredAt time.Time  `json:"last_occurred_at"`
	AcknowledgedAt *time.Time `json:"acknowledged_at"`
	AcknowledgedBy *string    `json:"acknowledged_by"`
	ResolvedAt     *time.Time `json:"resolved_at"`
}

// ListAlerts: GET /api/v1/alerts?state=open|resolved|all  (default: open)
func ListAlerts(db *pgxpool.Pool, log *slog.Logger) http.HandlerFunc {
	const query = `
		SELECT a.id, s.station_code, c.connector_no, a.kind, a.code, a.severity, a.message,
		       a.occurrences, a.opened_at, a.last_occurred_at,
		       a.acknowledged_at, a.acknowledged_by, a.resolved_at
		FROM fault_alerts a
		JOIN stations s ON s.id = a.station_id
		LEFT JOIN connectors c ON c.id = a.connector_id
		WHERE ($1::text = 'all'
		    OR ($1::text = 'open' AND a.resolved_at IS NULL)
		    OR ($1::text = 'resolved' AND a.resolved_at IS NOT NULL))
		AND a.tenant_id = $2 ORDER BY a.opened_at DESC
		LIMIT 100`

	return func(w http.ResponseWriter, r *http.Request) {
		state := r.URL.Query().Get("state")
		if state == "" {
			state = "open"
		}
		if state != "open" && state != "resolved" && state != "all" {
			http.Error(w, "state must be open, resolved or all", http.StatusBadRequest)
			return
		}

		rows, err := db.Query(r.Context(), query, state, scopeTenant(r))
		if err != nil {
			log.Error("list alerts failed", "err", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		defer rows.Close()

		items := []AlertDTO{}
		for rows.Next() {
			var a AlertDTO
			if err := rows.Scan(&a.ID, &a.StationCode, &a.ConnectorNo, &a.Kind, &a.Code,
				&a.Severity, &a.Message, &a.Occurrences, &a.OpenedAt, &a.LastOccurredAt,
				&a.AcknowledgedAt, &a.AcknowledgedBy, &a.ResolvedAt); err != nil {
				log.Error("scan failed", "err", err)
				http.Error(w, "internal error", http.StatusInternalServerError)
				return
			}
			items = append(items, a)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(items)
	}
}

var errAlertNotFound = errors.New("alert not found")

// AcknowledgeAlert: POST /api/v1/alerts/{id}/acknowledge   body (optional): {"by":"name"}
// Pehla acknowledge jeet-ta hai (dobara call karne se naam nahi badalta).
// Login abhi nahi hai (M9 mein aayega), isliye actor ka naam body se aata hai.
func AcknowledgeAlert(db *pgxpool.Pool, log *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := uuid.Parse(r.PathValue("id"))
		if err != nil {
			http.Error(w, "invalid alert id", http.StatusBadRequest)
			return
		}

		var body struct {
			By string `json:"by"`
		}
		if r.Body != nil {
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
			if err := dec.Decode(&body); err != nil && !errors.Is(err, io.EOF) {
				http.Error(w, "invalid JSON body", http.StatusBadRequest)
				return
			}
		}
		by := strings.TrimSpace(scopeEmail(r))
		if by == "" {
			by = "operator"
		}
		if len(by) > 100 {
			http.Error(w, "'by' is too long", http.StatusBadRequest)
			return
		}

		var ackAt time.Time
		var ackBy string
		err = pgx.BeginFunc(r.Context(), db, func(tx pgx.Tx) error {
			var tenantID uuid.UUID
			err := tx.QueryRow(r.Context(), `
				UPDATE fault_alerts
				SET acknowledged_at = COALESCE(acknowledged_at, now()),
				    acknowledged_by = COALESCE(acknowledged_by, $2)
				WHERE id = $1 AND tenant_id = $3
				RETURNING tenant_id, acknowledged_at, acknowledged_by`, id, by, scopeTenant(r)).Scan(&tenantID, &ackAt, &ackBy)
			if errors.Is(err, pgx.ErrNoRows) {
				return errAlertNotFound
			}
			if err != nil {
				return err
			}
			_, err = tx.Exec(r.Context(), `
				INSERT INTO audit_logs (tenant_id, actor_id, action, resource_type, resource_id, metadata)
				VALUES ($1, $2, 'alert.acknowledge', 'alert', $3, '{}')`, tenantID, by, id.String())
			return err
		})
		switch {
		case errors.Is(err, errAlertNotFound):
			http.Error(w, "alert not found", http.StatusNotFound)
			return
		case err != nil:
			log.Error("acknowledge failed", "err", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": id, "acknowledged_at": ackAt, "acknowledged_by": ackBy,
		})
	}
}
