package handlers

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/Amaidk7/gridpulse/internal/ocpp/actions"
	"github.com/Amaidk7/gridpulse/internal/ocpp/frame"
	"github.com/Amaidk7/gridpulse/internal/station"
)

type Handler struct {
	Stations          *station.Repo
	HeartbeatInterval int
	Log               *slog.Logger
}

// HandleCall takes a CALL from a station and returns the bytes to send back.
func (h *Handler) HandleCall(ctx context.Context, st *station.Station, f *frame.Frame) []byte {
	switch f.Action {
	case "BootNotification":
		return h.boot(ctx, st, f)
	case "Heartbeat":
		return h.heartbeat(ctx, st, f)
	default:
		return frame.NewCallError(f.ID, "NotImplemented", "action not supported: "+f.Action)
	}
}

func (h *Handler) boot(ctx context.Context, st *station.Station, f *frame.Frame) []byte {
	var req actions.BootNotificationReq
	if err := json.Unmarshal(f.Payload, &req); err != nil ||
		req.ChargePointVendor == "" || req.ChargePointModel == "" {
		return frame.NewCallError(f.ID, "FormationViolation", "invalid BootNotification payload")
	}
	if err := h.Stations.RecordBoot(ctx, st.ID, req.ChargePointVendor, req.ChargePointModel, req.FirmwareVersion); err != nil {
		h.Log.Error("record boot failed", "station", st.Code, "err", err)
		return frame.NewCallError(f.ID, "InternalError", "could not process request")
	}
	h.Log.Info("boot accepted", "station", st.Code, "vendor", req.ChargePointVendor, "model", req.ChargePointModel)
	return result(f.ID, actions.BootNotificationResp{
		Status:      "Accepted",
		CurrentTime: now(),
		Interval:    h.HeartbeatInterval,
	})
}

func (h *Handler) heartbeat(ctx context.Context, st *station.Station, f *frame.Frame) []byte {
	if err := h.Stations.Touch(ctx, st.ID); err != nil {
		h.Log.Error("heartbeat update failed", "station", st.Code, "err", err)
		return frame.NewCallError(f.ID, "InternalError", "could not process request")
	}
	return result(f.ID, actions.HeartbeatResp{CurrentTime: now()})
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

func result(id string, payload any) []byte {
	b, err := frame.NewCallResult(id, payload)
	if err != nil {
		return frame.NewCallError(id, "InternalError", "could not encode response")
	}
	return b
}
