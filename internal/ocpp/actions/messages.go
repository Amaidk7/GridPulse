package actions

// ---- Common ----

type EmptyResp struct{}

type IDTagInfo struct {
	Status     string `json:"status"` // Accepted | Blocked | Expired | Invalid | ConcurrentTx
	ExpiryDate string `json:"expiryDate,omitempty"`
}

// ---- BootNotification / Heartbeat ----

type BootNotificationReq struct {
	ChargePointVendor string `json:"chargePointVendor"`
	ChargePointModel  string `json:"chargePointModel"`
	FirmwareVersion   string `json:"firmwareVersion,omitempty"`
}

type BootNotificationResp struct {
	Status      string `json:"status"`
	CurrentTime string `json:"currentTime"`
	Interval    int    `json:"interval"`
}

type HeartbeatResp struct {
	CurrentTime string `json:"currentTime"`
}

// ---- StatusNotification ----

type StatusNotificationReq struct {
	ConnectorID     int    `json:"connectorId"`
	ErrorCode       string `json:"errorCode"`
	Status          string `json:"status"`
	Info            string `json:"info,omitempty"`
	Timestamp       string `json:"timestamp,omitempty"`
	VendorID        string `json:"vendorId,omitempty"`
	VendorErrorCode string `json:"vendorErrorCode,omitempty"`
}

// ---- Authorize ----

type AuthorizeReq struct {
	IDTag string `json:"idTag"`
}

type AuthorizeResp struct {
	IDTagInfo IDTagInfo `json:"idTagInfo"`
}

// ---- StartTransaction ----

type StartTransactionReq struct {
	ConnectorID int    `json:"connectorId"`
	IDTag       string `json:"idTag"`
	MeterStart  int    `json:"meterStart"`
	Timestamp   string `json:"timestamp"`
}

type StartTransactionResp struct {
	IDTagInfo     IDTagInfo `json:"idTagInfo"`
	TransactionID int       `json:"transactionId"`
}

// ---- MeterValues ----

type SampledValue struct {
	Value     string `json:"value"`
	Context   string `json:"context,omitempty"`
	Format    string `json:"format,omitempty"`
	Measurand string `json:"measurand,omitempty"`
	Phase     string `json:"phase,omitempty"`
	Location  string `json:"location,omitempty"`
	Unit      string `json:"unit,omitempty"`
}

type MeterValue struct {
	Timestamp    string         `json:"timestamp"`
	SampledValue []SampledValue `json:"sampledValue"`
}

type MeterValuesReq struct {
	ConnectorID   int          `json:"connectorId"`
	TransactionID *int         `json:"transactionId,omitempty"`
	MeterValue    []MeterValue `json:"meterValue"`
}

// ---- StopTransaction ----

type StopTransactionReq struct {
	IDTag         string `json:"idTag,omitempty"`
	MeterStop     int    `json:"meterStop"`
	Timestamp     string `json:"timestamp"`
	TransactionID int    `json:"transactionId"`
	Reason        string `json:"reason,omitempty"`
}

type StopTransactionResp struct {
	IDTagInfo *IDTagInfo `json:"idTagInfo,omitempty"`
}
