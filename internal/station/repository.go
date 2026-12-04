package station

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Amaidk7/gridpulse/internal/events"
	"github.com/Amaidk7/gridpulse/internal/outbox"
)

var ErrUnauthorized = errors.New("station unauthorized")

type Station struct {
	ID       uuid.UUID
	TenantID uuid.UUID
	Code     string
}

type Repo struct{ db *pgxpool.Pool }

func NewRepo(db *pgxpool.Pool) *Repo { return &Repo{db: db} }

func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (r *Repo) Authenticate(ctx context.Context, code, token string) (*Station, error) {
	rows, err := r.db.Query(ctx,
		`SELECT id, tenant_id, auth_token_hash FROM stations WHERE station_code = $1`, code)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	want := HashToken(token)
	var found *Station
	for rows.Next() {
		var s Station
		var hash string
		if err := rows.Scan(&s.ID, &s.TenantID, &hash); err != nil {
			return nil, err
		}
		if subtle.ConstantTimeCompare([]byte(hash), []byte(want)) == 1 {
			s.Code = code
			found = &s
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if found == nil {
		return nil, ErrUnauthorized
	}
	return found, nil
}

// RecordBoot: station update + outbox event, ek hi transaction mein.
func (r *Repo) RecordBoot(ctx context.Context, st *Station, vendor, model, firmware string) error {
	return pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			UPDATE stations
			SET vendor = $2, model = $3, firmware = NULLIF($4, ''),
			    connection_status = 'online', last_seen_at = now()
			WHERE id = $1`, st.ID, vendor, model, firmware); err != nil {
			return err
		}
		return outbox.Insert(ctx, tx, outbox.Event{
			Topic:         events.TopicStationLifecycle,
			Key:           st.ID.String(),
			TenantID:      st.TenantID,
			AggregateType: "station",
			AggregateID:   st.ID,
			EventType:     events.StationBootAccepted,
			Payload: events.StationBootAcceptedPayload{
				StationID:   st.ID.String(),
				StationCode: st.Code,
				Vendor:      vendor,
				Model:       model,
				Firmware:    firmware,
			},
		})
	})
}

func (r *Repo) Touch(ctx context.Context, id uuid.UUID) error {
	_, err := r.db.Exec(ctx, `
		UPDATE stations SET connection_status = 'online', last_seen_at = now()
		WHERE id = $1`, id)
	return err
}

func (r *Repo) SetOffline(ctx context.Context, id uuid.UUID) error {
	_, err := r.db.Exec(ctx, `UPDATE stations SET connection_status = 'offline' WHERE id = $1`, id)
	return err
}