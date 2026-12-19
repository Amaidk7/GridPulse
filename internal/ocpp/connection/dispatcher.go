package connection

import (
	"context"
	"encoding/json"
	"time"

	"github.com/Amaidk7/gridpulse/internal/metrics"
	"github.com/Amaidk7/gridpulse/internal/ocpp/frame"
	"github.com/google/uuid"
)

const dispatchInterval = 500 * time.Millisecond

// RunDispatcher tab tak chalta hai jab tak ctx cancel na ho.
func (s *Server) RunDispatcher(ctx context.Context) {
	t := time.NewTicker(dispatchInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.dispatchOnce(ctx)
		}
	}
}

func (s *Server) dispatchOnce(ctx context.Context) {
	ids := s.registry().ConnectedIDs()
	if len(ids) == 0 {
		return
	}
	claimed, err := s.Commands.ClaimPending(ctx, ids)
	if err != nil {
		if ctx.Err() == nil {
			s.Log.Error("claim commands failed", "err", err)
		}
		return
	}
	for _, c := range claimed {
		msg, err := frame.NewCall(c.MessageID, c.Type, json.RawMessage(c.Payload))
		if err != nil {
			s.failCommand(ctx, c.ID, "could not encode command: "+err.Error())
			continue
		}
		if err := s.registry().Send(c.StationID, msg); err != nil {
			s.failCommand(ctx, c.ID, "could not send to station: "+err.Error())
			continue
		}
		metrics.CommandsDispatched.Inc()
		s.Log.Info("command sent to station", "command_id", c.ID, "type", c.Type, "message_id", c.MessageID)
	}
}

func (s *Server) failCommand(ctx context.Context, id uuid.UUID, reason string) {
	if err := s.Commands.MarkFailed(ctx, id, reason); err != nil {
		s.Log.Error("mark command failed", "command_id", id, "err", err)
		return
	}
	s.Log.Warn("command failed before reaching the station", "command_id", id, "reason", reason)
}
