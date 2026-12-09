
package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Amaidk7/gridpulse/internal/events"
	"github.com/Amaidk7/gridpulse/internal/inbox"
	"github.com/Amaidk7/gridpulse/internal/metrics"
)

const EnergyConsumerName = "session-energy-projection"

type EnergyProjection struct {
	DB  *pgxpool.Pool
	Log *slog.Logger
}

func (p *EnergyProjection) Handle(ctx context.Context, env events.Envelope) error {
	if env.EventType != events.SessionStopped {
		return nil // is consumer ko baaki events se matlab nahi
	}

	var pl events.SessionStoppedPayload
	if err := json.Unmarshal(env.Payload, &pl); err != nil {
		return PermanentError{Err: fmt.Errorf("decode SessionStopped payload: %w", err)}
	}

	eventID, err := uuid.Parse(env.EventID)
	if err != nil {
		return PermanentError{Err: fmt.Errorf("bad event_id: %w", err)}
	}

	tenantID, err := uuid.Parse(env.TenantID)
	if err != nil {
		return PermanentError{Err: fmt.Errorf("bad tenant_id: %w", err)}
	}

	stationID, err := uuid.Parse(pl.StationID)
	if err != nil {
		return PermanentError{Err: fmt.Errorf("bad station_id: %w", err)}
	}

	if pl.EnergyWh == nil {
		return nil // meter anomaly wale session ko total mein nahi jodte
	}

	return pgx.BeginFunc(ctx, p.DB, func(tx pgx.Tx) error {
		first, err := inbox.Claim(ctx, tx, EnergyConsumerName, eventID)
		if err != nil {
			return err
		}

		if !first {
			metrics.InboxDuplicates.WithLabelValues(EnergyConsumerName).Inc()
			p.Log.Info("duplicate event skipped", "event_id", env.EventID)
			return nil
		}

		_, err = tx.Exec(ctx, `
			INSERT INTO station_energy_daily (tenant_id, station_id, day, energy_wh, sessions)
			VALUES ($1, $2, ($3::timestamptz AT TIME ZONE 'UTC')::date, $4, 1)
			ON CONFLICT (station_id, day) DO UPDATE
			SET energy_wh = station_energy_daily.energy_wh + EXCLUDED.energy_wh,
			    sessions  = station_energy_daily.sessions + 1`,
			tenantID, stationID, pl.StoppedAt, int64(*pl.EnergyWh))

		return err
	})
}
