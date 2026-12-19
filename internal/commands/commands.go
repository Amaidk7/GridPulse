package commands

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/Amaidk7/gridpulse/internal/events"
	"github.com/Amaidk7/gridpulse/internal/metrics"
	"github.com/Amaidk7/gridpulse/internal/outbox"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Allowlist: sirf ye do command types station tak ja sakte hain.
const (
	TypeRemoteStop  = "RemoteStopTransaction"
	TypeRemoteStart = "RemoteStartTransaction"
)

func ValidType(t string) bool { return t == TypeRemoteStop || t == TypeRemoteStart }

type Repo struct{ db *pgxpool.Pool }

func NewRepo(db *pgxpool.Pool) *Repo { return &Repo{db: db} }

// redactedCopy payload se RFID tag hata deta hai.
func redactedCopy(p map[string]any) map[string]any {
	out := make(map[string]any, len(p))
	for k, v := range p {
		if k != "idTag" {
			out[k] = v
		}
	}
	return out
}

var eventForStatus = map[string]string{
	"accepted":  events.RemoteCommandAccepted,
	"rejected":  events.RemoteCommandRejected,
	"timed_out": events.RemoteCommandTimedOut,
	"failed":    events.RemoteCommandFailed,
}

func emit(ctx context.Context, tx pgx.Tx, id, tenantID, stationID uuid.UUID,
	cmdType, status, requestedBy, errText string, at time.Time) error {
	metrics.CommandsFinished.WithLabelValues(status).Inc()
	return outbox.Insert(ctx, tx, outbox.Event{
		Topic:         events.TopicCommandResult,
		Key:           id.String(),
		TenantID:      tenantID,
		AggregateType: "command",
		AggregateID:   id,
		EventType:     eventForStatus[status],
		OccurredAt:    at,
		Payload: events.CommandResultPayload{
			CommandID:   id.String(),
			StationID:   stationID.String(),
			CommandType: cmdType,
			Status:      status,
			RequestedBy: requestedBy,
			Error:       errText,
		},
	})
}

// ---------- Create ----------

// TypeSetChargingProfile sirf andar se (smart-charging worker) banta hai.
// ValidType mein jaanbujh ke nahi hai, to operator API se ye bheja nahi ja sakta.
const TypeSetChargingProfile = "SetChargingProfile"

type CreateParams struct {
	TenantID    uuid.UUID
	StationID   uuid.UUID
	Type        string
	Payload     map[string]any // exact OCPP payload
	RequestedBy string
	Reason      string
	Timeout     time.Duration
	// FailReason khali nahi hai to command pehle se 'failed' bannega (jaise station offline).
	FailReason string
}

type Created struct {
	ID        uuid.UUID
	Status    string
	CreatedAt time.Time
	TimeoutAt time.Time
}

// Create apni transaction mein command banata hai.
func (r *Repo) Create(ctx context.Context, p CreateParams) (Created, error) {
	var c Created
	err := pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		var err error
		c, err = CreateTx(ctx, tx, p)
		return err
	})
	return c, err
}

// CreateTx command ka irada pehle DB mein likhta hai (PDF: "persist command intent first"),
// saath mein audit log, usi transaction mein jo caller ne di hai.
// Audit metadata mein idTag kabhi nahi jata.
func CreateTx(ctx context.Context, tx pgx.Tx, p CreateParams) (Created, error) {
	payload := p.Payload
	status := "pending"
	var errText *string
	if p.FailReason != "" {
		status = "failed"
		e := p.FailReason
		errText = &e
		payload = redactedCopy(payload) // ye command kabhi bheja nahi jayega, tag rakhne ki zarurat nahi
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return Created{}, err
	}

	var c Created
	// finished_at DB se aata hai (clock_timestamp), taaki created_at se hamesha baad ka ho
	if err := tx.QueryRow(ctx, `
		INSERT INTO commands
		    (tenant_id, station_id, command_type, request_payload, status,
		     requested_by, error, finished_at, timeout_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7,
		        CASE WHEN $5 = 'failed' THEN clock_timestamp() END,
		        now() + make_interval(secs => $8))
		RETURNING id, status, created_at, timeout_at`,
		p.TenantID, p.StationID, p.Type, body, status, p.RequestedBy,
		errText, p.Timeout.Seconds()).Scan(&c.ID, &c.Status, &c.CreatedAt, &c.TimeoutAt); err != nil {
		return Created{}, err
	}

	meta, _ := json.Marshal(map[string]string{"type": p.Type, "reason": p.Reason})
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_logs (tenant_id, actor_id, action, resource_type, resource_id, metadata)
		VALUES ($1, $2, 'command.request', 'command', $3, $4)`,
		p.TenantID, p.RequestedBy, c.ID.String(), meta); err != nil {
		return Created{}, err
	}
	if status == "failed" {
		if err := emit(ctx, tx, c.ID, p.TenantID, p.StationID, p.Type, status,
			p.RequestedBy, p.FailReason, time.Now().UTC()); err != nil {
			return Created{}, err
		}
	}
	return c, nil
}

// ---------- Gateway: claim aur send ----------

type Claimed struct {
	ID        uuid.UUID
	TenantID  uuid.UUID
	StationID uuid.UUID
	Type      string
	MessageID string
	Payload   []byte // exact OCPP payload (idTag ke saath), DB se tag ab hata diya gaya hai
}

// ClaimPending un stations ke pending commands uthata hai jo is gateway se connected hain.
// Ek hi statement mein: status=sent, message_id banta hai, aur idTag DB se hat jata hai.
// Send karne se PEHLE sent mark hota hai (at-most-once): crash hua to command timeout hoga,
// station ko do baar nahi jayega.
func (r *Repo) ClaimPending(ctx context.Context, stationIDs []uuid.UUID) ([]Claimed, error) {
	ids := make([]string, len(stationIDs))
	for i, id := range stationIDs {
		ids[i] = id.String()
	}
	rows, err := r.db.Query(ctx, `
		WITH picked AS (
		    SELECT id, request_payload FROM commands
		    WHERE status = 'pending' AND station_id::text = ANY($1) AND timeout_at > now()
		    ORDER BY created_at
		    LIMIT 20
		    FOR UPDATE SKIP LOCKED
		), upd AS (
		    UPDATE commands c
		    SET status = 'sent', sent_at = now(), message_id = gen_random_uuid()::text,
		        request_payload = c.request_payload - 'idTag'
		    FROM picked p
		    WHERE c.id = p.id
		    RETURNING c.id, c.tenant_id, c.station_id, c.command_type, c.message_id
		)
		SELECT upd.id, upd.tenant_id, upd.station_id, upd.command_type, upd.message_id, picked.request_payload
		FROM upd JOIN picked ON picked.id = upd.id`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Claimed
	for rows.Next() {
		var c Claimed
		if err := rows.Scan(&c.ID, &c.TenantID, &c.StationID, &c.Type, &c.MessageID, &c.Payload); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// MarkFailed: bhejna fail hua (socket band, encode error...).
func (r *Repo) MarkFailed(ctx context.Context, id uuid.UUID, reason string) error {
	return pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		var tenantID, stationID uuid.UUID
		var cmdType, requestedBy string
		err := tx.QueryRow(ctx, `
			UPDATE commands
			SET status = 'failed', error = $2, finished_at = now(),
			    request_payload = request_payload - 'idTag'
			WHERE id = $1 AND status IN ('pending', 'sent')
			RETURNING tenant_id, station_id, command_type, requested_by`, id, reason).
			Scan(&tenantID, &stationID, &cmdType, &requestedBy)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // pehle se final status mein hai
		}
		if err != nil {
			return err
		}
		return emit(ctx, tx, id, tenantID, stationID, cmdType, "failed", requestedBy, reason, time.Now().UTC())
	})
}

// ---------- Station ka jawab ----------

type Response struct {
	MessageID        string
	IsError          bool
	Payload          []byte
	ErrorCode        string
	ErrorDescription string
}

// HandleResponse station ka CALLRESULT/CALLERROR command se milata hai (message ID se).
// handled=false ka matlab: koi 'sent' command nahi mila (late reply ya anjaan ID).
func (r *Repo) HandleResponse(ctx context.Context, tenantID, stationID uuid.UUID, resp Response) (bool, error) {
	var status, errText string
	var respPayload any
	switch {
	case resp.IsError:
		status = "failed"
		errText = resp.ErrorCode + ": " + resp.ErrorDescription
	default:
		var body struct {
			Status string `json:"status"`
		}
		if err := json.Unmarshal(resp.Payload, &body); err != nil {
			status, errText = "failed", "unreadable response payload"
		} else {
			respPayload = resp.Payload
			if body.Status == "Accepted" {
				status = "accepted"
			} else {
				status = "rejected"
				errText = "station answered " + body.Status
			}
		}
	}

	handled := false
	err := pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		var id uuid.UUID
		var cmdType, requestedBy string
		err := tx.QueryRow(ctx, `
			UPDATE commands
			SET status = $3, response_at = now(), finished_at = now(),
			    error = NULLIF($4, ''), response_payload = $5,
			    -- RemoteStop accept hua aur session pehle hi Stopped hai: effect confirm
			    confirmed_at = CASE
			        WHEN $3 = 'accepted' AND command_type = 'RemoteStopTransaction' AND EXISTS (
			            SELECT 1 FROM charging_sessions cs
			            WHERE cs.station_id = commands.station_id
			              AND cs.transaction_id = (request_payload->>'transactionId')::int
			              AND cs.status = 'Stopped')
			        THEN now() END,
			    request_payload = request_payload - 'idTag'
			WHERE station_id = $1 AND message_id = $2 AND status = 'sent'
			RETURNING id, command_type, requested_by`,
			stationID, resp.MessageID, status, errText, respPayload).Scan(&id, &cmdType, &requestedBy)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		handled = true
		return emit(ctx, tx, id, tenantID, stationID, cmdType, status, requestedBy, errText, time.Now().UTC())
	})
	return handled, err
}

// ---------- Timeout (monitor chalata hai) ----------

// TimeoutExpired un commands ko timed_out karta hai jinka timeout_at nikal gaya.
// Monitor alag process hai, to gateway mar jaye tab bhi ye chalta hai.
func TimeoutExpired(ctx context.Context, tx pgx.Tx) (int, error) {
	rows, err := tx.Query(ctx, `
		UPDATE commands
		SET status = 'timed_out', finished_at = now(),
		    error = 'no response from station within timeout',
		    request_payload = request_payload - 'idTag'
		WHERE status IN ('pending', 'sent') AND timeout_at < now()
		RETURNING id, tenant_id, station_id, command_type, requested_by`)
	if err != nil {
		return 0, err
	}
	type expired struct {
		id, tenantID, stationID uuid.UUID
		cmdType, requestedBy    string
	}
	var list []expired
	for rows.Next() {
		var e expired
		if err := rows.Scan(&e.id, &e.tenantID, &e.stationID, &e.cmdType, &e.requestedBy); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, e := range list {
		if err := emit(ctx, tx, e.id, e.tenantID, e.stationID, e.cmdType, "timed_out",
			e.requestedBy, "no response from station within timeout", time.Now().UTC()); err != nil {
			return 0, err
		}
	}
	metrics.CommandTimeouts.Add(float64(len(list)))
	return len(list), nil
}
