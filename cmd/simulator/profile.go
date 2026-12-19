package main

import (
	"encoding/json"
	"math"
	"strconv"

	"github.com/Amaidk7/gridpulse/internal/ocpp/actions"
	"github.com/Amaidk7/gridpulse/internal/ocpp/frame"
)

// handleSetChargingProfile OCPP 1.6 SetChargingProfile sunta hai. Sirf TxProfile + W unit
// ke saath, chalte hue transaction ke liye maanta hai; baaki ko Rejected bolta hai.
func (s *sim) handleSetChargingProfile(l *link, f *frame.Frame) {
	var req struct {
		ConnectorID int `json:"connectorId"`
		Profile     struct {
			TransactionID *int   `json:"transactionId"`
			Purpose       string `json:"chargingProfilePurpose"`
			Schedule      struct {
				Unit    string `json:"chargingRateUnit"`
				Periods []struct {
					StartPeriod int     `json:"startPeriod"`
					Limit       float64 `json:"limit"`
				} `json:"chargingSchedulePeriod"`
			} `json:"chargingSchedule"`
		} `json:"csChargingProfiles"`
	}
	if err := json.Unmarshal(f.Payload, &req); err != nil {
		_ = l.write(frame.NewCallError(f.ID, "FormationViolation", "bad payload"))
		return
	}

	status := "Rejected"
	p := req.Profile
	if p.Purpose == "TxProfile" && p.TransactionID != nil && p.Schedule.Unit == "W" &&
		len(p.Schedule.Periods) > 0 && p.Schedule.Periods[0].Limit >= 0 {
		limitW := int64(math.Round(p.Schedule.Periods[0].Limit))
		if s.applyLimit(*p.TransactionID, limitW) {
			status = "Accepted"
			s.log.Info("charging limit applied", "transaction_id", *p.TransactionID, "limit_w", limitW)
		}
	}
	if status == "Rejected" {
		s.log.Warn("charging profile rejected")
	}
	if b, err := frame.NewCallResult(f.ID, map[string]string{"status": status}); err == nil {
		_ = l.write(b)
	}
}

// applyLimit true deta hai agar ye transaction abhi is station par sach mein chal raha hai.
func (s *sim) applyLimit(txID int, limitW int64) bool {
	s.activeMu.Lock()
	defer s.activeMu.Unlock()
	if s.active == nil || s.active.txID == 0 || s.active.txID != txID {
		return false
	}
	s.active.limited = true
	s.active.limitW = limitW
	return true
}

// currentPowerW: station ki asli power = min(apni max, mili hui limit)
func (s *sim) currentPowerW(act *activeSession) int64 {
	s.activeMu.Lock()
	defer s.activeMu.Unlock()
	p := int64(s.opts.powerKW * 1000)
	if act.limited && act.limitW < p {
		p = act.limitW
	}
	return p
}

// syncSuspendState: limit 0 W ho gayi to SuspendedEVSE, wapas power mili to Charging.
func (s *sim) syncSuspendState(call callFn, connector int, powerW int64, suspended *bool) error {
	switch {
	case powerW == 0 && !*suspended:
		*suspended = true
		return s.status(call, connector, "SuspendedEVSE", "NoError")
	case powerW > 0 && *suspended:
		*suspended = false
		return s.status(call, connector, "Charging", "NoError")
	}
	return nil
}

func (s *sim) meterValuesAt(connector, txID int, powerW int64) actions.MeterValuesReq {
	return actions.MeterValuesReq{
		ConnectorID:   connector,
		TransactionID: &txID,
		MeterValue: []actions.MeterValue{{
			Timestamp: nowStr(),
			SampledValue: []actions.SampledValue{
				{Value: strconv.Itoa(s.meterWh), Measurand: "Energy.Active.Import.Register", Unit: "Wh"},
				{Value: strconv.FormatInt(powerW, 10), Measurand: "Power.Active.Import", Unit: "W"},
			},
		}},
	}
}
