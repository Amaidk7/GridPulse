package actions

type BootNotificationReq struct {
	ChargePointVendor string `json:"chargePointVendor"`
	ChargePointModel  string `json:"chargePointModel"`
	FirmwareVersion   string `json:"firmwareVersion,omitempty"`
}

type BootNotificationResp struct {
	Status      string `json:"status"` // Accepted | Pending | Rejected
	CurrentTime string `json:"currentTime"`
	Interval    int    `json:"interval"` // heartbeat interval in seconds
}

type HeartbeatResp struct {
	CurrentTime string `json:"currentTime"`
}