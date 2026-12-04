package session

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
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
	Duplicate     bool // same message dobara aaya, purana transactionId wapas diya
	ConcurrentTx  bool // connector par pehle se alag active session hai
}

func (r *Repo) Start(ctx context.Context, tenantID, stationID uuid.UUID, connectorNo int,
	idTagHash string, meterStart int, startedAt time.Time) (StartResult, error) {

	var res StartResult
	startedAt = startedAt.UTC().Truncate(time.Microsecond) // Postgres microsecond tak rakhta hai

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

		// Atomic insert: agar active session pehle se hai to partial unique index rok deta hai
		err = tx.QueryRow(ctx, `
			INSERT INTO charging_sessions
			    (tenant_id, station_id, connector_id, id_tag_hash, started_at, start_wh, status)
			VALUES ($1, $2, $3, $4, $5, $6, 'Started')
			ON CONFLICT (station_id, connector_id) WHERE status IN ('Started', 'Metering')
			DO NOTHING
			RETURNING transaction_id`,
			tenantID, stationID, connID, idTagHash, startedAt, meterStart).Scan(&res.TransactionID)
		if err == nil {
			return nil // naya session ban gaya
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}

		// Conflict: dekho ye duplicate message hai ya sach mein doosra session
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

func (r *Repo) RecordSamples(ctx context.Context, stationID uuid.UUID, connectorNo int,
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

		// Session sirf isi station ka dhundho (station A, station B ke transaction mein likh na sake)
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
				// session nahi mila: sample phir bhi session_id NULL ke saath save hoga
			default:
				return err
			}
		}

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
					anomaly = s.Value < prev // cumulative meter peeche nahi jana chahiye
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
		}

		if sessionID != nil && res.Inserted > 0 {
			_, err = tx.Exec(ctx,
				`UPDATE charging_sessions SET status = 'Metering' WHERE id = $1 AND status = 'Started'`,
				*sessionID)
			return err
		}
		return nil
	})
	return res, err
}

// ---------- Stop ----------

type StopResult struct {
	Duplicate bool
	Anomaly   bool
	EnergyWh  *int
}

func (r *Repo) Stop(ctx context.Context, stationID uuid.UUID, txID, meterStop int,
	stoppedAt time.Time, reason string) (StopResult, error) {

	var res StopResult
	err := pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		var id uuid.UUID
		var status string
		var startWh int
		err := tx.QueryRow(ctx, `
			SELECT id, status, start_wh FROM charging_sessions
			WHERE transaction_id = $1 AND station_id = $2
			FOR UPDATE`, txID, stationID).Scan(&id, &status, &startWh)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnknownTransaction
		}
		if err != nil {
			return err
		}
		if status == "Stopped" {
			res.Duplicate = true // pehle se band hai, kuch mat badlo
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

		_, err = tx.Exec(ctx, `
			UPDATE charging_sessions
			SET status = 'Stopped', stopped_at = $2, stop_wh = $3,
			    energy_wh = $4, meter_anomaly = $5, stop_reason = $6
			WHERE id = $1`, id, stoppedAt, meterStop, energyArg, !ok, reason)
		return err
	})
	return res, err
}