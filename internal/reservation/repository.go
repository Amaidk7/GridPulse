package reservation

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Amaidk7/gridpulse/internal/idtag"
)

var (
	ErrConflict           = errors.New("reservation overlaps an existing one")
	ErrNotFound           = errors.New("reservation not found")
	ErrCancelWindowClosed = errors.New("cancellation window closed")
)

// NotActiveError: reservation active nahi hai (pehle hi cancelled/expired/fulfilled).
type NotActiveError struct{ Status string }

func (e *NotActiveError) Error() string { return "reservation is already " + e.Status }

type Repo struct{ db *pgxpool.Pool }

func NewRepo(db *pgxpool.Pool) *Repo { return &Repo{db: db} }

type CreateParams struct {
	TenantID    uuid.UUID
	ConnectorID uuid.UUID
	IDTag       string
	RequestedBy string
	StartAt     time.Time
	EndAt       time.Time
}

type Reservation struct {
	ID        uuid.UUID
	Status    string
	StartAt   time.Time
	EndAt     time.Time
	CreatedAt time.Time
}

// isExclusionViolation: Postgres ka 23P01 = exclusion constraint toota (overlap).
func isExclusionViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23P01"
}

// Create booking banata hai.
//  1. Connector ka advisory lock: ek connector ke creators line mein lagte hain.
//     Ye sirf deadlock/traffic kam karta hai, guarantee nahi deta.
//  2. INSERT. ASLI guarantee reservations_no_overlap constraint deti hai: overlap hua
//     to Postgres INSERT ko reject karta hai (ErrConflict), chahe lock ho ya na ho.
func (r *Repo) Create(ctx context.Context, p CreateParams) (Reservation, error) {
	var res Reservation
	err := pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`,
			"reservation:"+p.ConnectorID.String()); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `
			INSERT INTO reservations (tenant_id, connector_id, id_tag_hash, requested_by, start_at, end_at)
			VALUES ($1, $2, $3, $4, $5, $6)
			RETURNING id, status, start_at, end_at, created_at`,
			p.TenantID, p.ConnectorID, idtag.Hash(p.IDTag), p.RequestedBy,
			p.StartAt.UTC(), p.EndAt.UTC()).Scan(&res.ID, &res.Status, &res.StartAt, &res.EndAt, &res.CreatedAt); err != nil {
			return err
		}
		meta, _ := json.Marshal(map[string]any{
			"connector_id": p.ConnectorID, "start_at": p.StartAt.UTC(), "end_at": p.EndAt.UTC(),
		})
		_, err := tx.Exec(ctx, `
			INSERT INTO audit_logs (tenant_id, actor_id, action, resource_type, resource_id, metadata)
			VALUES ($1, $2, 'reservation.create', 'reservation', $3, $4)`,
			p.TenantID, p.RequestedBy, res.ID.String(), meta) // idTag audit mein kabhi nahi
		return err
	})
	if isExclusionViolation(err) {
		return Reservation{}, ErrConflict
	}
	return res, err
}

// FindConflict batata hai kaun si booking is window se takra rahi hai (UI ke liye "conflict feedback").
// Sirf time dikhata hai, kisi ka naam ya tag nahi.
func (r *Repo) FindConflict(ctx context.Context, connectorID uuid.UUID, start, end time.Time) (*Window, error) {
	var w Window
	err := r.db.QueryRow(ctx, `
		SELECT start_at, end_at FROM reservations
		WHERE connector_id = $1 AND status IN ('active', 'fulfilled')
		  AND tstzrange(start_at, end_at, '[)') && tstzrange($2, $3, '[)')
		ORDER BY start_at LIMIT 1`, connectorID, start.UTC(), end.UTC()).Scan(&w.Start, &w.End)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &w, nil
}

// Cancel policy: sirf 'active' reservation, aur sirf start_at se PEHLE.
func (r *Repo) Cancel(ctx context.Context, id, tenant uuid.UUID, by string) error {
	return pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		var tenantID uuid.UUID
		var status string
		var beforeStart bool
		err := tx.QueryRow(ctx, `
			SELECT tenant_id, status, start_at > now()
			FROM reservations WHERE id = $1
			AND tenant_id = $2 FOR UPDATE`, id, tenant).Scan(&tenantID, &status, &beforeStart)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if status != "active" {
			return &NotActiveError{Status: status}
		}
		if !beforeStart {
			return ErrCancelWindowClosed
		}
		if _, err := tx.Exec(ctx, `
			UPDATE reservations
			SET status = 'cancelled', status_reason = 'cancelled', status_changed_at = now()
			WHERE id = $1`, id); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO audit_logs (tenant_id, actor_id, action, resource_type, resource_id, metadata)
			VALUES ($1, $2, 'reservation.cancel', 'reservation', $3, '{}')`,
			tenantID, by, id.String())
		return err
	})
}

// ---------- Dusre hisson ke liye helpers (transaction ke andar chalte hain) ----------

// BlocksTx true deta hai agar connector par is waqt kisi AUR driver ki reservation chal rahi hai.
func BlocksTx(ctx context.Context, tx pgx.Tx, connectorID uuid.UUID, idTagHash string) (bool, error) {
	var blocked bool
	err := tx.QueryRow(ctx, `
		SELECT EXISTS (
		    SELECT 1 FROM reservations
		    WHERE connector_id = $1 AND status IN ('active', 'fulfilled')
		      AND id_tag_hash <> $2
		      AND start_at <= now() AND now() < end_at)`, connectorID, idTagHash).Scan(&blocked)
	return blocked, err
}

// FulfillTx: reserved driver ka session shuru hua to uski reservation 'fulfilled' ho jati hai.
// uuid.Nil milta hai agar koi matching reservation nahi thi.
func FulfillTx(ctx context.Context, tx pgx.Tx, connectorID uuid.UUID, idTagHash string, sessionID uuid.UUID) (uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `
		UPDATE reservations
		SET status = 'fulfilled', session_id = $3, status_changed_at = now()
		WHERE id = (
		    SELECT id FROM reservations
		    WHERE connector_id = $1 AND id_tag_hash = $2 AND status = 'active'
		      AND start_at - make_interval(secs => $4) <= now() AND now() < end_at
		    ORDER BY start_at LIMIT 1
		    FOR UPDATE)
		RETURNING id`, connectorID, idTagHash, sessionID, EarlyStartGrace.Seconds()).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, nil
	}
	return id, err
}

// ExpireDue no-show wali reservations band karta hai: start_at + grace nikal gaya (ya end_at
// nikal gaya) aur koi session shuru nahi hua. Slot khali ho jata hai.
func ExpireDue(ctx context.Context, tx pgx.Tx, noShowGrace time.Duration) (int64, error) {
	tag, err := tx.Exec(ctx, `
		UPDATE reservations
		SET status = 'expired', status_reason = 'no_show', status_changed_at = now()
		WHERE status = 'active'
		  AND LEAST(start_at + make_interval(secs => $1), end_at) < now()`, noShowGrace.Seconds())
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}
