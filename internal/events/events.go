package events

import (
	"encoding/json"
	"time"
)

const (
	TopicStationLifecycle = "gridpulse.station.lifecycle.v1"
	TopicConnectorStatus  = "gridpulse.connector.status.v1"
	TopicChargingSession  = "gridpulse.charging.session.v1"
	TopicDLQ              = "gridpulse.dlq.v1"
)

const (
	StationBootAccepted    = "StationBootAccepted"
	ConnectorStatusChanged = "ConnectorStatusChanged"
	SessionStarted         = "SessionStarted"
	MeterSampleRecorded    = "MeterSampleRecorded"
	SessionStopped         = "SessionStopped"
)

// Envelope: har event is wrapper mein Kafka pe jaata hai (PDF ka format).
type Envelope struct {
	EventID       string          `json:"event_id"`
	EventType     string          `json:"event_type"`
	SchemaVersion int             `json:"schema_version"`
	OccurredAt    time.Time       `json:"occurred_at"`
	TenantID      string          `json:"tenant_id"`
	AggregateType string          `json:"aggregate_type"`
	AggregateID   string          `json:"aggregate_id"`
	CorrelationID string          `json:"correlation_id"`
	CausationID   string          `json:"causation_id,omitempty"`
	Payload       json.RawMessage `json:"payload"`
}

type StationBootAcceptedPayload struct {
	StationID   string `json:"station_id"`
	StationCode string `json:"station_code"`
	Vendor      string `json:"vendor"`
	Model       string `json:"model"`
	Firmware    string `json:"firmware,omitempty"`
}

type ConnectorStatusChangedPayload struct {
	StationID   string `json:"station_id"`
	ConnectorID string `json:"connector_id"`
	ConnectorNo int    `json:"connector_no"`
	OldStatus   string `json:"old_status"`
	NewStatus   string `json:"new_status"`
	ErrorCode   string `json:"error_code"`
	Expected    bool   `json:"expected"`
}

type SessionStartedPayload struct {
	SessionID     string    `json:"session_id"`
	TransactionID int       `json:"transaction_id"`
	StationID     string    `json:"station_id"`
	ConnectorID   string    `json:"connector_id"`
	ConnectorNo   int       `json:"connector_no"`
	StartWh       int       `json:"start_wh"`
	StartedAt     time.Time `json:"started_at"`
}

type SamplePayload struct {
	SampledAt time.Time `json:"sampled_at"`
	Measurand string    `json:"measurand"`
	Phase     string    `json:"phase,omitempty"`
	Unit      string    `json:"unit"`
	Value     float64   `json:"value"`
	Anomaly   bool      `json:"anomaly"`
}

type MeterSampleRecordedPayload struct {
	SessionID   *string         `json:"session_id"` // nil agar sample kisi session se juda nahi
	StationID   string          `json:"station_id"`
	ConnectorID string          `json:"connector_id"`
	ConnectorNo int             `json:"connector_no"`
	Samples     []SamplePayload `json:"samples"`
}

type SessionStoppedPayload struct {
	SessionID     string    `json:"session_id"`
	TransactionID int       `json:"transaction_id"`
	StationID     string    `json:"station_id"`
	ConnectorID   string    `json:"connector_id"`
	ConnectorNo   int       `json:"connector_no"`
	StopWh        int       `json:"stop_wh"`
	EnergyWh      *int      `json:"energy_wh"` // nil agar meter anomaly
	MeterAnomaly  bool      `json:"meter_anomaly"`
	Reason        string    `json:"reason"`
	StoppedAt     time.Time `json:"stopped_at"`
}


const TopicStationFault = "gridpulse.station.fault.v1"

const (
	StationFaultDetected = "StationFaultDetected"
	FaultResolved        = "FaultResolved"
)

type FaultDetectedPayload struct {
	AlertID     string  `json:"alert_id"`
	StationID   string  `json:"station_id"`
	ConnectorID *string `json:"connector_id"`
	Kind        string  `json:"kind"`
	Code        string  `json:"code"`
	Severity    string  `json:"severity"`
	Message     string  `json:"message"`
	Occurrences int     `json:"occurrences"`
	Created     bool    `json:"created"` // true = naya alert, false = repeat count badha
}

type FaultResolvedPayload struct {
	AlertID     string    `json:"alert_id"`
	StationID   string    `json:"station_id"`
	ConnectorID *string   `json:"connector_id"`
	Kind        string    `json:"kind"`
	Code        string    `json:"code"`
	ResolvedAt  time.Time `json:"resolved_at"`
}


const TopicCommandResult = "gridpulse.command.result.v1"

const (
	RemoteCommandAccepted = "RemoteCommandAccepted"
	RemoteCommandRejected = "RemoteCommandRejected"
	RemoteCommandTimedOut = "RemoteCommandTimedOut"
	RemoteCommandFailed   = "RemoteCommandFailed"
)

// CommandResultPayload mein koi idTag nahi hota.
type CommandResultPayload struct {
	CommandID   string `json:"command_id"`
	StationID   string `json:"station_id"`
	CommandType string `json:"command_type"`
	Status      string `json:"status"`
	RequestedBy string `json:"requested_by"`
	Error       string `json:"error,omitempty"`
}



const TopicSitePower = "gridpulse.site.power.v1"

const PowerAllocationCalculated = "PowerAllocationCalculated"

type PowerAllocationItem struct {
	SessionID     string `json:"session_id"`
	TransactionID int    `json:"transaction_id"`
	ConnectorNo   int    `json:"connector_no"`
	RequestedW    int64  `json:"requested_w"`
	AllocatedW    int64  `json:"allocated_w"`
	Constrained   bool   `json:"constrained"`
	Reason        string `json:"reason,omitempty"`
}

// PowerAllocationPayload mein koi RFID tag nahi hota.
type PowerAllocationPayload struct {
	SiteID      string                `json:"site_id"`
	Policy      string                `json:"policy"`
	LimitW      int64                 `json:"limit_w"`
	NonEVLoadW  int64                 `json:"non_ev_load_w"`
	AvailableW  int64                 `json:"available_w"`
	AllocatedW  int64                 `json:"allocated_w"`
	Allocations []PowerAllocationItem `json:"allocations"`
}

const StationConnectionChanged = "StationConnectionChanged"

type StationConnectionChangedPayload struct {
	StationID  string `json:"station_id"`
	Status     string `json:"status"` // online | offline
	Reason     string `json:"reason,omitempty"`
	Generation int64  `json:"generation"`
}