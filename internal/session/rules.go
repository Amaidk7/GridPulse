package session

// EnergyRegister OCPP ka default measurand hai jab charger kuch na bheje.
const EnergyRegister = "Energy.Active.Import.Register"

var validStopReasons = map[string]bool{
	"DeAuthorized": true, "EmergencyStop": true, "EVDisconnected": true,
	"HardReset": true, "Local": true, "Other": true, "PowerLoss": true,
	"Reboot": true, "Remote": true, "SoftReset": true, "UnlockCommand": true,
}

func ValidStopReason(r string) bool { return validStopReasons[r] }

// ComputeEnergy: energy = stop - start. Agar meter peeche gaya (stop < start)
// to ok=false aata hai. History ko chupke se ThikThak nahi karte, anomaly flag karte hain.
func ComputeEnergy(startWh, stopWh int) (energyWh int, ok bool) {
	if stopWh < startWh {
		return 0, false
	}
	return stopWh - startWh, true
}
