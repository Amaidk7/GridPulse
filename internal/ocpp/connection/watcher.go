package connection

import (
	"context"
	"time"

	"github.com/google/uuid"
)

const credentialCheckInterval = 10 * time.Second

// RunCredentialWatcher: jin connected stations ke credentials us connection ke BAAD rotate ya
// revoke hue, unka connection band kar deta hai. Station naye password se hi wapas aa sakta hai.
func (s *Server) RunCredentialWatcher(ctx context.Context) {
	t := time.NewTicker(credentialCheckInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.kickStale(ctx)
		}
	}
}

func (s *Server) kickStale(ctx context.Context) {
	snap := s.registry().Snapshot()
	if len(snap) == 0 {
		return
	}
	ids := make([]uuid.UUID, 0, len(snap))
	for id := range snap {
		ids = append(ids, id)
	}
	requests, err := s.Stations.KickRequests(ctx, ids)
	if err != nil {
		if ctx.Err() == nil {
			s.Log.Error("credential check failed", "err", err)
		}
		return
	}
	for id, requestedAt := range requests {
		if connectedAt, ok := snap[id]; ok && requestedAt.After(connectedAt) {
			if s.registry().Kick(id) {
				s.Log.Warn("closed a connection: credentials were rotated or revoked", "station_id", id)
			}
		}
	}
}
