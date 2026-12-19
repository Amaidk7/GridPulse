package outbox

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Amaidk7/gridpulse/internal/metrics"
)

// RunBacklogSampler unpublished events ki ginti aur sabse purane ki umar gauge mein rakhta hai.
func RunBacklogSampler(ctx context.Context, db *pgxpool.Pool, every time.Duration, log *slog.Logger) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		var n int64
		var age float64
		err := db.QueryRow(ctx, `
			SELECT count(*), COALESCE(EXTRACT(EPOCH FROM now() - min(created_at)), 0)::float8
			FROM outbox_events WHERE published_at IS NULL`).Scan(&n, &age)
		if err != nil {
			if ctx.Err() == nil {
				log.Warn("outbox backlog sample failed", "err", err)
			}
		} else {
			metrics.OutboxPending.Set(float64(n))
			metrics.OutboxOldestPendingAge.Set(age)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
