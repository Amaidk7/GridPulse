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

	"github.com/Amaidk7/gridpulse/internal/commands"
)

const commandTimeout = 30 * time.Second

type commandRequest struct {
	Type          string `json:"type"`
	TransactionID *int   `json:"transaction_id"`
	ConnectorID   *int   `json:"connector_id"`
	IDTag         string `json:"id_tag"`
	RequestedBy   string `json:"requested_by"`
	Reason        string `json:"reason"`
}

type problem struct {
	status int
	code   string
	detail string
}

// CreateCommand: POST /api/v1/stations/{code}/commands
// Command DB mein likhta hai aur turant 202 deta hai. Request ko station ke jawab tak
// khula nahi rakhte (PDF). Status ke liye GET /api/v1/commands/{id}.
func CreateCommand(db *pgxpool.Pool, repo *commands.Repo, log *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()

		var req commandRequest
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			writeProblem(w, http.StatusBadRequest, "invalid_body", "body must be valid JSON with known fields only")
			return
		}
		if !commands.ValidType(req.Type) {
			writeProblem(w, http.StatusUnprocessableEntity, "unsupported_command_type",
				"allowed types: RemoteStopTransaction, RemoteStartTransaction")
			return
		}
		by := strings.TrimSpace(scopeEmail(r))
		if by == "" {
			by = "operator"
		}
		reason := strings.TrimSpace(req.Reason)
		if len(by) > 100 || len(reason) > 200 {
			writeProblem(w, http.StatusUnprocessableEntity, "field_too_long", "requested_by max 100, reason max 200 characters")
			return
		}

		var stationID, tenantID uuid.UUID
		var connStatus string
		err := db.QueryRow(ctx, `
			SELECT id, tenant_id, connection_status FROM stations
			WHERE station_code = $1 AND tenant_id = $2 ORDER BY created_at LIMIT 1`, r.PathValue("code"), scopeTenant(r)).

			Scan(&stationID, &tenantID, &connStatus)
		if errors.Is(err, pgx.ErrNoRows) {
			writeProblem(w, http.StatusNotFound, "station_not_found", "no station with this code")
			return
		}
		if err != nil {
			log.Error("station lookup failed", "err", err)
			writeProblem(w, http.StatusInternalServerError, "internal_error", "could not process request")
			return
		}

		payload, prob := buildPayload(ctx, db, log, stationID, req)
		if prob != nil {
			writeProblem(w, prob.status, prob.code, prob.detail)
			return
		}

		p := commands.CreateParams{
			TenantID: tenantID, StationID: stationID, Type: req.Type, Payload: payload,
			RequestedBy: by, Reason: reason, Timeout: commandTimeout,
		}
		if connStatus != "online" {
			p.FailReason = "station is offline"
		}
		created, err := repo.Create(ctx, p)
		if err != nil {
			log.Error("create command failed", "err", err)
			writeProblem(w, http.StatusInternalServerError, "internal_error", "could not create command")
			return
		}

		resp := map[string]any{
			"command_id": created.ID, "status": created.Status,
			"created_at": created.CreatedAt, "timeout_at": created.TimeoutAt,
		}
		code := http.StatusAccepted
		if p.FailReason != "" {
			resp["error"] = p.FailReason
			code = http.StatusConflict
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Location", "/api/v1/commands/"+created.ID.String())
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(resp)
	}
}

// buildPayload har command type ka input check karta hai aur exact OCPP payload banata hai.
func buildPayload(ctx context.Context, db *pgxpool.Pool, log *slog.Logger,
	stationID uuid.UUID, req commandRequest) (map[string]any, *problem) {

	internal := &problem{http.StatusInternalServerError, "internal_error", "could not process request"}

	switch req.Type {
	case commands.TypeRemoteStop:
		if req.TransactionID == nil || *req.TransactionID < 1 {
			return nil, &problem{http.StatusUnprocessableEntity, "invalid_transaction_id", "transaction_id (>= 1) is required"}
		}
		var status string
		err := db.QueryRow(ctx, `
			SELECT status FROM charging_sessions
			WHERE transaction_id = $1 AND station_id = $2`, *req.TransactionID, stationID).Scan(&status)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, &problem{http.StatusNotFound, "transaction_not_found", "no such transaction on this station"}
		}
		if err != nil {
			log.Error("session lookup failed", "err", err)
			return nil, internal
		}
		if status == "Stopped" {
			return nil, &problem{http.StatusConflict, "session_already_stopped", "this transaction is already stopped"}
		}
		return map[string]any{"transactionId": *req.TransactionID}, nil

	case commands.TypeRemoteStart:
		if req.ConnectorID == nil || *req.ConnectorID < 1 {
			return nil, &problem{http.StatusUnprocessableEntity, "invalid_connector_id", "connector_id (>= 1) is required"}
		}
		if req.IDTag == "" || len(req.IDTag) > 20 {
			return nil, &problem{http.StatusUnprocessableEntity, "invalid_id_tag", "id_tag must be 1-20 characters"}
		}
		var one int
		err := db.QueryRow(ctx, `
			SELECT 1 FROM connectors WHERE station_id = $1 AND connector_no = $2`,
			stationID, *req.ConnectorID).Scan(&one)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, &problem{http.StatusNotFound, "connector_not_found", "no such connector on this station"}
		}
		if err != nil {
			log.Error("connector lookup failed", "err", err)
			return nil, internal
		}
		err = db.QueryRow(ctx, `
			SELECT 1 FROM charging_sessions cs
			JOIN connectors c ON c.id = cs.connector_id
			WHERE c.station_id = $1 AND c.connector_no = $2 AND cs.status IN ('Started', 'Metering')
			LIMIT 1`, stationID, *req.ConnectorID).Scan(&one)
		if err == nil {
			return nil, &problem{http.StatusConflict, "connector_busy", "this connector already has an active session"}
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			log.Error("active session lookup failed", "err", err)
			return nil, internal
		}
		return map[string]any{"connectorId": *req.ConnectorID, "idTag": req.IDTag}, nil
	}
	return nil, &problem{http.StatusUnprocessableEntity, "unsupported_command_type", "unsupported command type"}
}

// ---------- Status endpoint ----------

type CommandDTO struct {
	ID            uuid.UUID  `json:"id"`
	StationCode   string     `json:"station_code"`
	Type          string     `json:"type"`
	Status        string     `json:"status"`
	RequestedBy   string     `json:"requested_by"`
	TransactionID *int       `json:"transaction_id"`
	ConnectorID   *int       `json:"connector_id"`
	Error         *string    `json:"error"`
	CreatedAt     time.Time  `json:"created_at"`
	SentAt        *time.Time `json:"sent_at"`
	ResponseAt    *time.Time `json:"response_at"`
	FinishedAt    *time.Time `json:"finished_at"`
	ConfirmedAt   *time.Time `json:"confirmed_at"`
	TimeoutAt     time.Time  `json:"timeout_at"`
}

// GetCommand: GET /api/v1/commands/{id}. RFID tag kabhi wapas nahi diya jata.
func GetCommand(db *pgxpool.Pool, log *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := uuid.Parse(r.PathValue("id"))
		if err != nil {
			writeProblem(w, http.StatusBadRequest, "invalid_id", "command id must be a UUID")
			return
		}
		var c CommandDTO
		err = db.QueryRow(r.Context(), `
			SELECT c.id, s.station_code, c.command_type, c.status, c.requested_by,
			       (c.request_payload->>'transactionId')::int,
			       (c.request_payload->>'connectorId')::int,
			       c.error, c.created_at, c.sent_at, c.response_at, c.finished_at,
			       c.confirmed_at, c.timeout_at
			FROM commands c JOIN stations s ON s.id = c.station_id
			WHERE c.id = $1 AND c.tenant_id = $2`, id, scopeTenant(r)).Scan(&c.ID, &c.StationCode, &c.Type, &c.Status, &c.RequestedBy,
			&c.TransactionID, &c.ConnectorID, &c.Error, &c.CreatedAt, &c.SentAt,
			&c.ResponseAt, &c.FinishedAt, &c.ConfirmedAt, &c.TimeoutAt)
		if errors.Is(err, pgx.ErrNoRows) {
			writeProblem(w, http.StatusNotFound, "command_not_found", "no such command")
			return
		}
		if err != nil {
			log.Error("get command failed", "err", err)
			writeProblem(w, http.StatusInternalServerError, "internal_error", "could not load command")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(c)
	}
}