package alerts

import (
	"testing"

	"github.com/google/uuid"
)

func TestSeverityFor(t *testing.T) {
	cases := map[string]string{
		"GroundFailure":        "critical",
		"OverCurrentFailure":   "critical",
		"ConnectorLockFailure": "major",
		"EVCommunicationError": "major",
		"WeakSignal":           "warning",
		"SomethingNew":         "warning",
	}
	for code, want := range cases {
		if got := SeverityFor(code); got != want {
			t.Errorf("%s: got %s want %s", code, got, want)
		}
	}
}

func TestScopeKey(t *testing.T) {
	st := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	cn := uuid.MustParse("22222222-2222-2222-2222-222222222222")

	withConn := ScopeKey(st, &cn, "GroundFailure")
	if withConn != "11111111-1111-1111-1111-111111111111:22222222-2222-2222-2222-222222222222:GroundFailure" {
		t.Fatalf("unexpected key %s", withConn)
	}
	if ScopeKey(st, nil, "HEARTBEAT_MISSED") != "11111111-1111-1111-1111-111111111111:-:HEARTBEAT_MISSED" {
		t.Fatal("station-level key wrong")
	}
	if ScopeKey(st, &cn, "A") == ScopeKey(st, &cn, "B") {
		t.Fatal("different codes must give different keys")
	}
}
