package station

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"time"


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
		`SELECT id, tenant_id, auth_token_hash FROM stations WHERE station_code = $1 AND credentials_revoked_at IS NULL`, code)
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


// BeginConnection: generation badhata hai aur 'connected' event likhta hai.
func (r *Repo) BeginConnection(ctx context.Context, id uuid.UUID) (int64, error) {
	var gen int64
	err := pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `
			UPDATE stations SET connection_generation = connection_generation + 1
			WHERE id = $1 RETURNING connection_generation`, id).Scan(&gen); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO connection_events (station_id, event, generation)
			VALUES ($1, 'connected', $2)`, id, gen)
		return err
	})
	return gen, err
}

// EmitConnectionChanged station ke online/offline hone ka event outbox mein likhta hai.
func EmitConnectionChanged(ctx context.Context, tx pgx.Tx, tenantID, stationID uuid.UUID,
	status, reason string, gen int64) error {
	return outbox.Insert(ctx, tx, outbox.Event{
		Topic:         events.TopicStationLifecycle,
		Key:           stationID.String(),
		TenantID:      tenantID,
		AggregateType: "station",
		AggregateID:   stationID,
		EventType:     events.StationConnectionChanged,
		Payload: events.StationConnectionChangedPayload{
			StationID: stationID.String(), Status: status, Reason: reason, Generation: gen,
		},
	})
}

// EndConnection: station ko offline SIRF tab karta hai jab ye connection abhi bhi latest ho.
// superseded=true ka matlab naya connection pehle se aa chuka hai, to offline nahi kiya.
func (r *Repo) EndConnection(ctx context.Context, id uuid.UUID, gen int64, reason string) (superseded bool, err error) {
	err = pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		var tenantID uuid.UUID
		err := tx.QueryRow(ctx, `
			UPDATE stations SET connection_status = 'offline'
			WHERE id = $1 AND connection_generation = $2
			RETURNING tenant_id`, id, gen).Scan(&tenantID)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			superseded = true
		case err != nil:
			return err
		}

		event := "disconnected"
		if superseded {
			event = "superseded"
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO connection_events (station_id, event, generation, reason)
			VALUES ($1, $2, $3, $4)`, id, event, gen, reason); err != nil {
			return err
		}
		if !superseded {
			// Event mein generic reason (internal address/error text bahar nahi jata)
			return EmitConnectionChanged(ctx, tx, tenantID, id, "offline", "disconnected", gen)
		}
		return nil
	})
	return superseded, err
}



// KickRequests: in stations ke liye "connection kaato" ka request kab hua (agar hua ho).
func (r *Repo) KickRequests(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]time.Time, error) {
	strs := make([]string, len(ids))
	for i, id := range ids {
		strs[i] = id.String()
	}
	rows, err := r.db.Query(ctx, `
		SELECT id, kick_requested_at FROM stations
		WHERE id::text = ANY($1) AND kick_requested_at IS NOT NULL`, strs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[uuid.UUID]time.Time)
	for rows.Next() {
		var id uuid.UUID
		var at time.Time
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		out[id] = at
	}
	return out, rows.Err()
}