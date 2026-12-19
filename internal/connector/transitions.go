package connector

import "errors"

var ErrInvalidStatus = errors.New("invalid connector status")

var validStatuses = map[string]bool{
	"Available": true, "Preparing": true, "Charging": true,
	"SuspendedEVSE": true, "SuspendedEV": true, "Finishing": true,
	"Reserved": true, "Unavailable": true, "Faulted": true,
}

var validErrorCodes = map[string]bool{
	"ConnectorLockFailure": true, "EVCommunicationError": true, "GroundFailure": true,
	"HighTemperature": true, "InternalError": true, "LocalListConflict": true,
	"NoError": true, "OtherError": true, "OverCurrentFailure": true,
	"OverVoltage": true, "PowerMeterFailure": true, "PowerSwitchFailure": true,
	"ReaderFailure": true, "ResetFailure": true, "UnderVoltage": true, "WeakSignal": true,
}

// expectedNext: jo transitions normal maane jaate hain.
// Faulted aur Unavailable pe kisi bhi state se ja sakte hain (neeche alag handle hota hai).
var expectedNext = map[string][]string{
	"Available":     {"Preparing", "Charging", "Reserved"},
	"Preparing":     {"Available", "Charging", "SuspendedEV", "SuspendedEVSE", "Finishing"},
	"Charging":      {"SuspendedEV", "SuspendedEVSE", "Finishing", "Available"},
	"SuspendedEV":   {"Charging", "SuspendedEVSE", "Finishing", "Available"},
	"SuspendedEVSE": {"Charging", "SuspendedEV", "Finishing", "Available"},
	"Finishing":     {"Available", "Preparing"},
	"Reserved":      {"Available", "Preparing"},
	"Unavailable":   {"Available", "Preparing", "Reserved"},
	"Faulted":       {"Available", "Unavailable", "Preparing"},
}

func ValidStatus(s string) bool    { return validStatuses[s] }
func ValidErrorCode(s string) bool { return validErrorCodes[s] }

// CheckTransition batata hai ki from -> to expected hai ya nahi.
// Unknown "to" status par error aata hai (message reject hoga).
// Unexpected transition par error NAHI aata: charger hi sach hai, hum sirf flag karte hain.
func CheckTransition(from, to string) (expected bool, err error) {
	if !ValidStatus(to) {
		return false, ErrInvalidStatus
	}
	if from == "" || from == to {
		return true, nil
	}
	if to == "Faulted" || to == "Unavailable" {
		return true, nil
	}
	for _, next := range expectedNext[from] {
		if next == to {
			return true, nil
		}
	}
	return false, nil
}
