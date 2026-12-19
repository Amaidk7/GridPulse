package monitor

import (
	"context"

	"github.com/Amaidk7/gridpulse/internal/metrics"
)

// staleAfterSeconds API ke staleAfter aur dashboard ke 90 ke barabar.
const staleAfterSeconds = 90.0

// sampleState poore fleet ka haal gauges mein rakhta hai. Station-wise metrics nahi:
// hazaaron stations par ye cardinality bomb ban jata.
func (m *Monitor) sampleState(ctx context.Context) error {
	var online, offline, stale int64
	var maxAge float64
	if err := m.DB.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE connection_status = 'online'),
		       count(*) FILTER (WHERE connection_status = 'offline'),
		       count(*) FILTER (WHERE connection_status = 'online'
		                          AND (last_seen_at IS NULL OR last_seen_at < now() - make_interval(secs => $1))),
		       COALESCE(max(EXTRACT(EPOCH FROM now() - last_seen_at))
		                FILTER (WHERE connection_status = 'online'), 0)::float8
		FROM stations`, staleAfterSeconds).Scan(&online, &offline, &stale, &maxAge); err != nil {
		return err
	}
	metrics.GPStations.WithLabelValues("online").Set(float64(online))
	metrics.GPStations.WithLabelValues("offline").Set(float64(offline))
	metrics.GPStations.WithLabelValues("stale").Set(float64(stale))
	metrics.GPHeartbeatAgeMax.Set(maxAge)

	var active int64
	if err := m.DB.QueryRow(ctx,
		`SELECT count(*) FROM charging_sessions WHERE status IN ('Started', 'Metering')`).Scan(&active); err != nil {
		return err
	}
	metrics.GPSessionsActive.Set(float64(active))

	rows, err := m.DB.Query(ctx, `
		SELECT severity, count(*) FROM fault_alerts WHERE resolved_at IS NULL GROUP BY severity`)
	if err != nil {
		return err
	}
	defer rows.Close()
	open := map[string]float64{"critical": 0, "major": 0, "warning": 0} // jo severity nahi hai wo 0 dikhe
	for rows.Next() {
		var sev string
		var n int64
		if err := rows.Scan(&sev, &n); err != nil {
			return err
		}
		open[sev] = float64(n)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for sev, n := range open {
		metrics.GPAlertsOpen.WithLabelValues(sev).Set(n)
	}

	var alloc, avail int64
	if err := m.DB.QueryRow(ctx, `
		SELECT COALESCE(sum(allocated_w), 0)::bigint, COALESCE(sum(available_w), 0)::bigint
		FROM site_power_snapshots`).Scan(&alloc, &avail); err != nil {
		return err
	}
	metrics.GPPowerAllocatedWatts.Set(float64(alloc))
	metrics.GPPowerAvailableWatts.Set(float64(avail))
	return nil
}
