package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"strconv"
	"time"

	"github.com/Amaidk7/gridpulse/internal/connector"
	"github.com/Amaidk7/gridpulse/internal/idtag"
	"github.com/Amaidk7/gridpulse/internal/ocpp/actions"
	"github.com/Amaidk7/gridpulse/internal/ocpp/frame"
	"github.com/Amaidk7/gridpulse/internal/outbox"
	"github.com/Amaidk7/gridpulse/internal/session"
	"github.com/Amaidk7/gridpulse/internal/station"
)

type Handler struct {
	Stations          *station.Repo
	Connectors        *connector.Repo
	IDTags            *idtag.Repo
	Sessions          *session.Repo
	HeartbeatInterval int
	Log               *slog.Logger
}

// HandleCall station ka CALL leta hai aur wapas bhejne wale bytes return karta hai.
func (h *Handler) HandleCall(ctx context.Context, st *station.Station, f *frame.Frame) []byte {
	ctx = outbox.WithCorrelationID(ctx, f.ID)
	switch f.Action {
	case "BootNotification":
		return h.boot(ctx, st, f)
	case "Heartbeat":
		return h.heartbeat(ctx, st, f)
	case "StatusNotification":
		return h.statusNotification(ctx, st, f)
	case "Authorize":
		return h.authorize(ctx, st, f)
	case "StartTransaction":
		return h.startTransaction(ctx, st, f)
	case "MeterValues":
		return h.meterValues(ctx, st, f)
	case "StopTransaction":
		return h.stopTransaction(ctx, st, f)
	default:
		return frame.NewCallError(f.ID, "NotImplemented", "action not supported: "+f.Action)
	}
}

// ---------------- Boot / Heartbeat ----------------

func (h *Handler) boot(ctx context.Context, st *station.Station, f *frame.Frame) []byte {
	var req actions.BootNotificationReq
	if err := json.Unmarshal(f.Payload, &req); err != nil ||
		req.ChargePointVendor == "" || req.ChargePointModel == "" {
		return violation(f.ID, "invalid BootNotification payload")
	}
	if err := h.Stations.RecordBoot(ctx, st, req.ChargePointVendor, req.ChargePointModel, req.FirmwareVersion); err != nil {
		h.Log.Error("record boot failed", "station", st.Code, "err", err)
		return internalErr(f.ID)
	}
	h.Log.Info("boot accepted", "station", st.Code, "vendor", req.ChargePointVendor, "model", req.ChargePointModel)
	return result(f.ID, actions.BootNotificationResp{
		Status: "Accepted", CurrentTime: now(), Interval: h.HeartbeatInterval,
	})
}

func (h *Handler) heartbeat(ctx context.Context, st *station.Station, f *frame.Frame) []byte {
	if err := h.Stations.Touch(ctx, st.ID); err != nil {
		h.Log.Error("heartbeat update failed", "station", st.Code, "err", err)
		return internalErr(f.ID)
	}
	return result(f.ID, actions.HeartbeatResp{CurrentTime: now()})
}

// ---------------- StatusNotification ----------------

func (h *Handler) statusNotification(ctx context.Context, st *station.Station, f *frame.Frame) []byte {
	var req actions.StatusNotificationReq
	if !hasFields(f.Payload, "connectorId", "errorCode", "status") ||
		json.Unmarshal(f.Payload, &req) != nil ||
		req.ConnectorID < 0 ||
		!connector.ValidStatus(req.Status) ||
		!connector.ValidErrorCode(req.ErrorCode) {
		return violation(f.ID, "invalid StatusNotification payload")
	}

	occurredAt := time.Now().UTC()
	if req.Timestamp != "" {
		ts, err := time.Parse(time.RFC3339, req.Timestamp)
		if err != nil {
			return violation(f.ID, "invalid timestamp")
		}
		occurredAt = ts
	}

	// connectorId 0 = poora station. Abhi iske liye alag table nahi hai, sirf log.
	if req.ConnectorID == 0 {
		h.Log.Info("station-level status", "station", st.Code, "status", req.Status)
		return result(f.ID, actions.EmptyResp{})
	}

	ch, err := h.Connectors.ApplyStatus(ctx, st.TenantID, st.ID, req.ConnectorID, req.Status, req.ErrorCode, occurredAt)
	switch {
	case errors.Is(err, connector.ErrUnknownConnector):
		return constraint(f.ID, "unknown connectorId")
	case err != nil:
		h.Log.Error("apply status failed", "station", st.Code, "err", err)
		return internalErr(f.ID)
	}

	switch {
	case ch.Stale:
		h.Log.Warn("stale status ignored", "station", st.Code, "connector", req.ConnectorID)
	case !ch.Expected:
		h.Log.Warn("unexpected status transition", "station", st.Code,
			"connector", req.ConnectorID, "from", ch.Old, "to", ch.New)
	case ch.Changed:
		h.Log.Info("connector status", "station", st.Code,
			"connector", req.ConnectorID, "from", ch.Old, "to", ch.New)
	}
	return result(f.ID, actions.EmptyResp{})
}

// ---------------- Authorize ----------------

func (h *Handler) authorize(ctx context.Context, st *station.Station, f *frame.Frame) []byte {
	var req actions.AuthorizeReq
	if !hasFields(f.Payload, "idTag") || json.Unmarshal(f.Payload, &req) != nil ||
		req.IDTag == "" || len(req.IDTag) > 20 {
		return violation(f.ID, "invalid Authorize payload")
	}
	status, err := h.IDTags.Status(ctx, st.TenantID, req.IDTag)
	if err != nil {
		h.Log.Error("authorize lookup failed", "station", st.Code, "err", err)
		return internalErr(f.ID)
	}
	// Dhyan do: idTag ko log mein print nahi karte
	h.Log.Info("authorize", "station", st.Code, "result", status)
	return result(f.ID, actions.AuthorizeResp{IDTagInfo: actions.IDTagInfo{Status: status}})
}

// ---------------- StartTransaction ----------------

func (h *Handler) startTransaction(ctx context.Context, st *station.Station, f *frame.Frame) []byte {
	var req actions.StartTransactionReq
	if !hasFields(f.Payload, "connectorId", "idTag", "meterStart", "timestamp") ||
		json.Unmarshal(f.Payload, &req) != nil ||
		req.ConnectorID < 1 || req.IDTag == "" || len(req.IDTag) > 20 || req.MeterStart < 0 {
		return violation(f.ID, "invalid StartTransaction payload")
	}
	ts, err := time.Parse(time.RFC3339, req.Timestamp)
	if err != nil {
		return violation(f.ID, "invalid timestamp")
	}

	status, err := h.IDTags.Status(ctx, st.TenantID, req.IDTag)
	if err != nil {
		h.Log.Error("tag lookup failed", "station", st.Code, "err", err)
		return internalErr(f.ID)
	}
	if status != "Accepted" {
		// Session nahi banta. OCPP mein transactionId field zaroori hai, isliye 0 bhejte hain.
		return result(f.ID, actions.StartTransactionResp{IDTagInfo: actions.IDTagInfo{Status: status}})
	}

	res, err := h.Sessions.Start(ctx, st.TenantID, st.ID, req.ConnectorID, idtag.Hash(req.IDTag), req.MeterStart, ts)
	switch {
	case errors.Is(err, session.ErrUnknownConnector):
		return constraint(f.ID, "unknown connectorId")
	case err != nil:
		h.Log.Error("start transaction failed", "station", st.Code, "err", err)
		return internalErr(f.ID)
	}

	if res.Reserved {
		h.Log.Warn("start refused: connector is reserved for another driver",
			"station", st.Code, "connector", req.ConnectorID)
		return result(f.ID, actions.StartTransactionResp{IDTagInfo: actions.IDTagInfo{Status: "Blocked"}})
	}

	if res.ConcurrentTx {
		h.Log.Warn("start refused: connector already has an active session", "station", st.Code, "connector", req.ConnectorID)
		return result(f.ID, actions.StartTransactionResp{IDTagInfo: actions.IDTagInfo{Status: "ConcurrentTx"}})
	}
	if res.Duplicate {
		h.Log.Info("duplicate StartTransaction ignored", "station", st.Code, "transaction_id", res.TransactionID)
	} else {
		h.Log.Info("session started", "station", st.Code, "connector", req.ConnectorID, "transaction_id", res.TransactionID)
	}
	return result(f.ID, actions.StartTransactionResp{
		IDTagInfo:     actions.IDTagInfo{Status: "Accepted"},
		TransactionID: res.TransactionID,
	})
}

// ---------------- MeterValues ----------------

func (h *Handler) meterValues(ctx context.Context, st *station.Station, f *frame.Frame) []byte {
	var req actions.MeterValuesReq
	if !hasFields(f.Payload, "connectorId", "meterValue") ||
		json.Unmarshal(f.Payload, &req) != nil ||
		req.ConnectorID < 0 || len(req.MeterValue) == 0 {
		return violation(f.ID, "invalid MeterValues payload")
	}
	if req.ConnectorID == 0 { // poore station ka main meter: abhi store nahi karte
		return result(f.ID, actions.EmptyResp{})
	}

	var samples []session.Sample
	for _, mv := range req.MeterValue {
		ts, err := time.Parse(time.RFC3339, mv.Timestamp)
		if err != nil {
			return violation(f.ID, "invalid meterValue timestamp")
		}
		for _, sv := range mv.SampledValue {
			if sv.Format == "SignedData" {
				continue
			}
			val, err := strconv.ParseFloat(sv.Value, 64)
			if err != nil || math.IsNaN(val) || math.IsInf(val, 0) {
				return violation(f.ID, "invalid sampledValue")
			}
			measurand := sv.Measurand
			if measurand == "" {
				measurand = session.EnergyRegister
			}
			unit := sv.Unit
			if unit == "" {
				unit = "Wh"
			}
			samples = append(samples, session.Sample{
				SampledAt: ts, Measurand: measurand, Phase: sv.Phase, Unit: unit, Value: val,
			})
		}
	}
	if len(samples) > 200 { // ek message mein badi limit, memory safe rakhne ke liye
		return violation(f.ID, "too many sampled values")
	}

	res, err := h.Sessions.RecordSamples(ctx, st.TenantID, st.ID, req.ConnectorID, req.TransactionID, samples)
	switch {
	case errors.Is(err, session.ErrUnknownConnector):
		return constraint(f.ID, "unknown connectorId")
	case err != nil:
		h.Log.Error("record samples failed", "station", st.Code, "err", err)
		return internalErr(f.ID)
	}
	if res.Anomalies > 0 {
		h.Log.Warn("meter anomaly flagged", "station", st.Code, "count", res.Anomalies)
	}
	if res.Duplicates > 0 {
		h.Log.Info("duplicate meter samples ignored", "station", st.Code, "count", res.Duplicates)
	}
	return result(f.ID, actions.EmptyResp{})
}

// ---------------- StopTransaction ----------------

func (h *Handler) stopTransaction(ctx context.Context, st *station.Station, f *frame.Frame) []byte {
	var req actions.StopTransactionReq
	if !hasFields(f.Payload, "meterStop", "timestamp", "transactionId") ||
		json.Unmarshal(f.Payload, &req) != nil || req.MeterStop < 0 {
		return violation(f.ID, "invalid StopTransaction payload")
	}
	ts, err := time.Parse(time.RFC3339, req.Timestamp)
	if err != nil {
		return violation(f.ID, "invalid timestamp")
	}
	if req.Reason != "" && !session.ValidStopReason(req.Reason) {
		return violation(f.ID, "invalid stop reason")
	}
	reason := req.Reason
	if reason == "" {
		reason = "Local"
	}

	res, err := h.Sessions.Stop(ctx, st.TenantID, st.ID, req.TransactionID, req.MeterStop, ts, reason)
	switch {
	case errors.Is(err, session.ErrUnknownTransaction):
		// Charger physical session band kar chuka hai, hum use undo nahi kar sakte.
		// Isliye warn karke accept karte hain. (M5 mein iske liye alert banega.)
		h.Log.Warn("stop for unknown transaction", "station", st.Code, "transaction_id", req.TransactionID)
		return result(f.ID, actions.StopTransactionResp{})
	case err != nil:
		h.Log.Error("stop transaction failed", "station", st.Code, "err", err)
		return internalErr(f.ID)
	}

	switch {
	case res.Duplicate:
		h.Log.Info("duplicate StopTransaction ignored", "station", st.Code, "transaction_id", req.TransactionID)
	case res.Anomaly:
		h.Log.Warn("session stopped with meter anomaly", "station", st.Code, "transaction_id", req.TransactionID)
	default:
		h.Log.Info("session stopped", "station", st.Code, "transaction_id", req.TransactionID, "energy_wh", *res.EnergyWh)
	}
	return result(f.ID, actions.StopTransactionResp{})
}

// ---------------- helpers ----------------

func now() string { return time.Now().UTC().Format(time.RFC3339) }

// hasFields check karta hai ki payload mein zaroori keys maujood hain
// (Go mein missing number 0 ban jaata hai, isliye alag se check zaroori hai).
func hasFields(payload json.RawMessage, keys ...string) bool {
	var m map[string]json.RawMessage
	if json.Unmarshal(payload, &m) != nil {
		return false
	}
	for _, k := range keys {
		if _, ok := m[k]; !ok {
			return false
		}
	}
	return true
}

func result(id string, payload any) []byte {
	b, err := frame.NewCallResult(id, payload)
	if err != nil {
		return frame.NewCallError(id, "InternalError", "could not encode response")
	}
	return b
}

func violation(id, msg string) []byte { return frame.NewCallError(id, "FormationViolation", msg) }
func constraint(id, msg string) []byte {
	return frame.NewCallError(id, "PropertyConstraintViolation", msg)
}
func internalErr(id string) []byte {
	return frame.NewCallError(id, "InternalError", "could not process request")
}
