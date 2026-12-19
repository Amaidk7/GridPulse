package session

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Amaidk7/gridpulse/internal/events"
	"github.com/Amaidk7/gridpulse/internal/outbox"
	"github.com/Amaidk7/gridpulse/internal/reservation"
)

var (
	ErrUnknownConnector   = errors.New("unknown connector")
	ErrUnknownTransaction = errors.New("unknown transaction")
)

type Repo struct{ db *pgxpool.Pool }

func NewRepo(db *pgxpool.Pool) *Repo { return &Repo{db: db} }

// ---------- Start ----------

type StartResult struct {
	TransactionID int
	Duplicate     bool
	ConcurrentTx  bool
	Reserved      bool      // connector kisi aur driver ki chalti reservation ke andar hai
	ReservationID uuid.UUID // is session ne jo reservation poori ki (uuid.Nil = koi nahi)
}

func (r *Repo) Start(ctx context.Context, tenantID, stationID uuid.UUID, connectorNo int,
	idTagHash string, meterStart int, startedAt time.Time) (StartResult, error) {

	var res StartResult
	startedAt = startedAt.UTC().Truncate(time.Microsecond)

	err := pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		var connID uuid.UUID
		err := tx.QueryRow(ctx,
			`SELECT id FROM connectors WHERE station_id = $1 AND connector_no = $2`,
			stationID, connectorNo).Scan(&connID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnknownConnector
		}
		if err != nil {
			return err
		}

		// Kisi aur driver ki chalti reservation connector ko rokti hai
		blocked, err := reservation.BlocksTx(ctx, tx, connID, idTagHash)
		if err != nil {
			return err
		}
		if blocked {
			res.Reserved = true
			return nil
		}

		var sessionID uuid.UUID
		err = tx.QueryRow(ctx, `
			INSERT INTO charging_sessions
			    (tenant_id, station_id, connector_id, id_tag_hash, started_at, start_wh, status)
			VALUES ($1, $2, $3, $4, $5, $6, 'Started')
			ON CONFLICT (station_id, connector_id) WHERE status IN ('Started', 'Metering')
			DO NOTHING
			RETURNING id, transaction_id`,
			tenantID, stationID, connID, idTagHash, startedAt, meterStart).Scan(&sessionID, &res.TransactionID)
		if err == nil {
			// Naya session bana: agar ye driver ki reservation thi to use fulfilled karo
			if res.ReservationID, err = reservation.FulfillTx(ctx, tx, connID, idTagHash, sessionID); err != nil {
				return err
			}
			return outbox.Insert(ctx, tx, outbox.Event{
				Topic:         events.TopicChargingSession,
				Key:           sessionID.String(),
				TenantID:      tenantID,
				AggregateType: "charging_session",
				AggregateID:   sessionID,
				EventType:     events.SessionStarted,
				OccurredAt:    startedAt,
				Payload: events.SessionStartedPayload{
					SessionID:     sessionID.String(),
					TransactionID: res.TransactionID,
					StationID:     stationID.String(),
					ConnectorID:   connID.String(),
					ConnectorNo:   connectorNo,
					StartWh:       meterStart,
					StartedAt:     startedAt,
				},
			})
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}

		// Conflict: duplicate message hai ya sach mein doosra session?
		var exTx, exStart int
		var exAt time.Time
		var exTag string
		err = tx.QueryRow(ctx, `
			SELECT transaction_id, start_wh, started_at, id_tag_hash
			FROM charging_sessions
			WHERE station_id = $1 AND connector_id = $2 AND status IN ('Started', 'Metering')`,
			stationID, connID).Scan(&exTx, &exStart, &exAt, &exTag)
		if err != nil {
			return err
		}
		if exStart == meterStart && exAt.Equal(startedAt) && exTag == idTagHash {
			res.TransactionID = exTx
			res.Duplicate = true
		} else {
			res.ConcurrentTx = true
		}
		return nil
	})
	return res, err
}

// ---------- Meter samples ----------

type Sample struct {
	SampledAt time.Time
	Measurand string
	Phase     string
	Unit      string
	Value     float64
}

type RecordResult struct {
	Inserted   int
	Duplicates int
	Anomalies  int
}

func (r *Repo) RecordSamples(ctx context.Context, tenantID, stationID uuid.UUID, connectorNo int,
	txID *int, samples []Sample) (RecordResult, error) {

	var res RecordResult
	err := pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		var connID uuid.UUID
		err := tx.QueryRow(ctx,
			`SELECT id FROM connectors WHERE station_id = $1 AND connector_no = $2`,
			stationID, connectorNo).Scan(&connID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnknownConnector
		}
		if err != nil {
			return err
		}

		var sessionID *uuid.UUID
		if txID != nil {
			var id uuid.UUID
			err := tx.QueryRow(ctx,
				`SELECT id FROM charging_sessions WHERE transaction_id = $1 AND station_id = $2`,
				*txID, stationID).Scan(&id)
			switch {
			case err == nil:
				sessionID = &id
			case errors.Is(err, pgx.ErrNoRows):
			default:
				return err
			}
		}

		var inserted []events.SamplePayload
		for _, s := range samples {
			anomaly := s.Value < 0
			if !anomaly && sessionID != nil && s.Measurand == EnergyRegister {
				var prev float64
				err := tx.QueryRow(ctx, `
					SELECT value::float8 FROM meter_samples
					WHERE session_id = $1 AND measurand = $2 AND sampled_at <= $3
					ORDER BY sampled_at DESC LIMIT 1`,
					*sessionID, EnergyRegister, s.SampledAt).Scan(&prev)
				switch {
				case err == nil:
					anomaly = s.Value < prev
				case errors.Is(err, pgx.ErrNoRows):
				default:
					return err
				}
			}

			tag, err := tx.Exec(ctx, `
				INSERT INTO meter_samples
				    (session_id, station_id, connector_id, sampled_at, measurand, phase, value, unit, anomaly)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
				ON CONFLICT (station_id, connector_id, measurand, phase, sampled_at) DO NOTHING`,
				sessionID, stationID, connID, s.SampledAt, s.Measurand, s.Phase, s.Value, s.Unit, anomaly)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				res.Duplicates++
				continue
			}
			res.Inserted++
			if anomaly {
				res.Anomalies++
			}
			inserted = append(inserted, events.SamplePayload{
				SampledAt: s.SampledAt.UTC(), Measurand: s.Measurand, Phase: s.Phase,
				Unit: s.Unit, Value: s.Value, Anomaly: anomaly,
			})
		}

		if len(inserted) == 0 {
			return nil // sab duplicate the: koi event nahi
		}

		key, aggType, aggID := connID.String(), "connector", connID
		var sessionIDStr *string
		if sessionID != nil {
			if _, err := tx.Exec(ctx,
				`UPDATE charging_sessions SET status = 'Metering' WHERE id = $1 AND status = 'Started'`,
				*sessionID); err != nil {
				return err
			}
			sid := sessionID.String()
			sessionIDStr = &sid
			key, aggType, aggID = sid, "charging_session", *sessionID
		}
		return outbox.Insert(ctx, tx, outbox.Event{
			Topic:         events.TopicChargingSession,
			Key:           key,
			TenantID:      tenantID,
			AggregateType: aggType,
			AggregateID:   aggID,
			EventType:     events.MeterSampleRecorded,
			Payload: events.MeterSampleRecordedPayload{
				SessionID:   sessionIDStr,
				StationID:   stationID.String(),
				ConnectorID: connID.String(),
				ConnectorNo: connectorNo,
				Samples:     inserted,
			},
		})
	})
	return res, err
}

// ---------- Stop ----------

type StopResult struct {
	Duplicate bool
	Anomaly   bool
	EnergyWh  *int
}

func (r *Repo) Stop(ctx context.Context, tenantID, stationID uuid.UUID, txID, meterStop int,
	stoppedAt time.Time, reason string) (StopResult, error) {

	var res StopResult
	err := pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		var id, connID uuid.UUID
		var status string
		var startWh, connectorNo int
		err := tx.QueryRow(ctx, `
			SELECT cs.id, cs.status, cs.start_wh, cs.connector_id, c.connector_no
			FROM charging_sessions cs
			JOIN connectors c ON c.id = cs.connector_id
			WHERE cs.transaction_id = $1 AND cs.station_id = $2
			FOR UPDATE OF cs`, txID, stationID).Scan(&id, &status, &startWh, &connID, &connectorNo)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnknownTransaction
		}
		if err != nil {
			return err
		}
		if status == "Stopped" {
			res.Duplicate = true // duplicate: koi naya event nahi
			return nil
		}

		var energyArg *int
		energy, ok := ComputeEnergy(startWh, meterStop)
		if ok {
			energyArg = &energy
			res.EnergyWh = &energy
		} else {
			res.Anomaly = true
		}

		if _, err := tx.Exec(ctx, `
			UPDATE charging_sessions
			SET status = 'Stopped', stopped_at = $2, stop_wh = $3,
			    energy_wh = $4, meter_anomaly = $5, stop_reason = $6
			WHERE id = $1`, id, stoppedAt, meterStop, energyArg, !ok, reason); err != nil {
			return err
		}

		// Remote stop ka asli effect dikha: station ne sach mein session band kiya
		if _, err := tx.Exec(ctx, `
			UPDATE commands SET confirmed_at = now()
			WHERE station_id = $1 AND command_type = 'RemoteStopTransaction'
			  AND status = 'accepted' AND confirmed_at IS NULL
			  AND (request_payload->>'transactionId')::int = $2`, stationID, txID); err != nil {
			return err
		}

		return outbox.Insert(ctx, tx, outbox.Event{
			Topic:         events.TopicChargingSession,
			Key:           id.String(),
			TenantID:      tenantID,
			AggregateType: "charging_session",
			AggregateID:   id,
			EventType:     events.SessionStopped,
			OccurredAt:    stoppedAt,
			Payload: events.SessionStoppedPayload{
				SessionID:     id.String(),
				TransactionID: txID,
				StationID:     stationID.String(),
				ConnectorID:   connID.String(),
				ConnectorNo:   connectorNo,
				StopWh:        meterStop,
				EnergyWh:      energyArg,
				MeterAnomaly:  !ok,
				Reason:        reason,
				StoppedAt:     stoppedAt.UTC(),
			},
		})
	})
	return res, err
}
