package session

import "testing"

func TestComputeEnergy(t *testing.T) {
	if e, ok := ComputeEnergy(1000, 1500); !ok || e != 500 {
		t.Fatalf("got %d %v", e, ok)
	}
	if e, ok := ComputeEnergy(0, 0); !ok || e != 0 {
		t.Fatalf("zero energy should be valid, got %d %v", e, ok)
	}
	if _, ok := ComputeEnergy(1500, 1000); ok {
		t.Fatal("decreasing meter must be flagged as anomaly")
	}
}

func TestValidStopReason(t *testing.T) {
	if !ValidStopReason("Local") || !ValidStopReason("PowerLoss") {
		t.Fatal("known reasons must be valid")
	}
	if ValidStopReason("Banana") {
		t.Fatal("unknown reason must be invalid")
	}
}
