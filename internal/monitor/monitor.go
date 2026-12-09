package monitor

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/Amaidk7/gridpulse/internal/alerts"
	"github.com/Amaidk7/gridpulse/internal/commands"
	"github.com/Amaidk7/gridpulse/internal/reservation"
	"github.com/Amaidk7/gridpulse/internal/station"
)

type Config struct {
	Interval       time.Duration
	HeartbeatGrace time.Duration
	SessionStale   time.Duration
	StormWindow    time.Duration
	StormThreshold int
	NoShowGrace    time.Duration
}

type Monitor struct {
	DB  *pgxpool.Pool
	Log *slog.Logger
	Cfg Config
}

func (m *Monitor) Run(ctx context.Context) {
	m.RunOnce(ctx)
	t := time.NewTicker(m.Cfg.Interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.RunOnce(ctx)
		}
	}
}

func (m *Monitor) RunOnce(ctx context.Context) {
	checks := []struct {
		name string
		fn   func(context.Context) error
	}{
		{"heartbeats", m.checkHeartbeats},
		{"stale sessions", m.checkStaleSessions},
		{"reconnect storms", m.checkStorms},
		{"command timeouts", m.checkCommandTimeouts},
		{"reservations", m.checkReservations},
		{"state metrics", m.sampleState},
	}
	for _, c := range checks {
		if err := c.fn(ctx); err != nil && ctx.Err() == nil {
			m.Log.Error("monitor check failed", "check", c.name, "err", err)
		}
	}
}

// ---------- Heartbeat missed ----------

func (m *Monitor) checkHeartbeats(ctx context.Context) error {
	return pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, tenant_id, station_code, connection_generation
			FROM stations
			WHERE connection_status = 'online'
			  AND last_seen_at < now() - make_interval(secs => $1)
			FOR UPDATE SKIP LOCKED`, m.Cfg.HeartbeatGrace.Seconds())
		if err != nil {
			return err
		}
		type stale struct {
			id, tenantID uuid.UUID
			code         string
			gen          int64
		}
		var list []stale
		for rows.Next() {
			var s stale
			if err := rows.Scan(&s.id, &s.tenantID, &s.code, &s.gen); err != nil {
				rows.Close()
				return err
			}
			list = append(list, s)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}

		for _, s := range list {
			if _, err := tx.Exec(ctx,
				`UPDATE stations SET connection_status = 'offline' WHERE id = $1`, s.id); err != nil {
				return err
			}

			if err := station.EmitConnectionChanged(ctx, tx, s.tenantID, s.id, "offline", "heartbeat_timeout", s.gen); err != nil {
				return err
			}
			
			if _, err := tx.Exec(ctx, `
				INSERT INTO connection_events (station_id, event, generation, reason)
				VALUES ($1, 'timeout', $2, 'no heartbeat within grace period')`, s.id, s.gen); err != nil {
				return err
			}
			res, err := alerts.Raise(ctx, tx, alerts.Alert{
				TenantID:  s.tenantID,
				StationID: s.id,
				Kind:      alerts.KindHeartbeatMissed,
				Code:      "HEARTBEAT_MISSED",
				Severity:  "major",
				Message:   fmt.Sprintf("no heartbeat from %s for over %s", s.code, m.Cfg.HeartbeatGrace),
			})
			if err != nil {
				return err
			}
			m.Log.Warn("station marked offline: heartbeat missed", "station", s.code, "alert_created", res.Created)
		}

		// Station wapas heartbeat bhej raha hai: alert resolve karo
		n, err := alerts.ResolveWhere(ctx, tx, `
			kind = 'heartbeat_missed' AND EXISTS (
			    SELECT 1 FROM stations s
			    WHERE s.id = fault_alerts.station_id
			      AND s.connection_status = 'online'
			      AND s.last_seen_at > now() - make_interval(secs => $1))`,
			m.Cfg.HeartbeatGrace.Seconds())
		if err != nil {
			return err
		}
		if n > 0 {
			m.Log.Info("heartbeat alerts resolved", "count", n)
		}
		return nil
	})
}

// ---------- Stale sessions ----------

// staleSessionCondition: active session jisme itne time se koi meter sample (server time se) nahi aaya.
const staleSessionCondition = `
	cs.status IN ('Started', 'Metering')
	AND COALESCE((SELECT max(m.received_at) FROM meter_samples m WHERE m.session_id = cs.id), cs.created_at)
	    < now() - make_interval(secs => $1)`

func (m *Monitor) checkStaleSessions(ctx context.Context) error {
	return pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT cs.tenant_id, cs.station_id, cs.connector_id, cs.transaction_id
			FROM charging_sessions cs
			WHERE `+staleSessionCondition, m.Cfg.SessionStale.Seconds())
		if err != nil {
			return err
		}
		type stale struct {
			tenantID, stationID, connectorID uuid.UUID
			txID                             int
		}
		var list []stale
		for rows.Next() {
			var s stale
			if err := rows.Scan(&s.tenantID, &s.stationID, &s.connectorID, &s.txID); err != nil {
				rows.Close()
				return err
			}
			list = append(list, s)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}

		for _, s := range list {
			connID := s.connectorID
			res, err := alerts.Raise(ctx, tx, alerts.Alert{
				TenantID:    s.tenantID,
				StationID:   s.stationID,
				ConnectorID: &connID,
				Kind:        alerts.KindStaleSession,
				Code:        "STALE_SESSION",
				Severity:    "major",
				Message: fmt.Sprintf("transaction %d has had no meter update for over %s",
					s.txID, m.Cfg.SessionStale),
			})
			if err != nil {
				return err
			}
			if res.Created {
				m.Log.Warn("stale session detected", "transaction_id", s.txID)
			}
		}

		// Connector par ab koi stale active session nahi: alert resolve
		n, err := alerts.ResolveWhere(ctx, tx, `
			kind = 'stale_session' AND NOT EXISTS (
			    SELECT 1 FROM charging_sessions cs
			    WHERE cs.connector_id = fault_alerts.connector_id
			      AND `+staleSessionCondition+`)`, m.Cfg.SessionStale.Seconds())
		if err != nil {
			return err
		}
		if n > 0 {
			m.Log.Info("stale-session alerts resolved", "count", n)
		}
		return nil
	})
}

// ---------- Reconnect storm ----------

func (m *Monitor) checkStorms(ctx context.Context) error {
	return pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT e.station_id, s.tenant_id, s.station_code, count(*)
			FROM connection_events e
			JOIN stations s ON s.id = e.station_id
			WHERE e.event = 'connected'
			  AND e.occurred_at > now() - make_interval(secs => $1)
			GROUP BY e.station_id, s.tenant_id, s.station_code
			HAVING count(*) >= $2`, m.Cfg.StormWindow.Seconds(), m.Cfg.StormThreshold)
		if err != nil {
			return err
		}
		type storm struct {
			stationID, tenantID uuid.UUID
			code                string
			connects            int64
		}
		var list []storm
		for rows.Next() {
			var s storm
			if err := rows.Scan(&s.stationID, &s.tenantID, &s.code, &s.connects); err != nil {
				rows.Close()
				return err
			}
			list = append(list, s)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}

		for _, s := range list {
			res, err := alerts.Raise(ctx, tx, alerts.Alert{
				TenantID:  s.tenantID,
				StationID: s.stationID,
				Kind:      alerts.KindReconnectStorm,
				Code:      "RECONNECT_STORM",
				Severity:  "warning",
				Message: fmt.Sprintf("%s connected %d times within %s",
					s.code, s.connects, m.Cfg.StormWindow),
			})
			if err != nil {
				return err
			}
			if res.Created {
				m.Log.Warn("reconnect storm detected", "station", s.code, "connects", s.connects)
			}
		}

		n, err := alerts.ResolveWhere(ctx, tx, `
			kind = 'reconnect_storm' AND (
			    SELECT count(*) FROM connection_events e
			    WHERE e.station_id = fault_alerts.station_id
			      AND e.event = 'connected'
			      AND e.occurred_at > now() - make_interval(secs => $1)) < $2`,
			m.Cfg.StormWindow.Seconds(), m.Cfg.StormThreshold)
		if err != nil {
			return err
		}
		if n > 0 {
			m.Log.Info("reconnect-storm alerts resolved", "count", n)
		}
		return nil
	})
}



// ---------- Command timeouts ----------

func (m *Monitor) checkCommandTimeouts(ctx context.Context) error {
	return pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		n, err := commands.TimeoutExpired(ctx, tx)
		if err != nil {
			return err
		}
		if n > 0 {
			m.Log.Warn("commands timed out", "count", n)
		}
		return nil
	})
}



// ---------- Reservation no-show ----------

func (m *Monitor) checkReservations(ctx context.Context) error {
	return pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		n, err := reservation.ExpireDue(ctx, tx, m.Cfg.NoShowGrace)
		if err != nil {
			return err
		}
		if n > 0 {
			m.Log.Info("reservations expired (no-show)", "count", n)
		}
		return nil
	})
}