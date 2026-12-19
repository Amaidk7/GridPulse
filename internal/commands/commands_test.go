package commands

import "testing"

func TestValidType(t *testing.T) {
	if !ValidType("RemoteStopTransaction") || !ValidType("RemoteStartTransaction") {
		t.Fatal("allowlisted types must be valid")
	}
	for _, bad := range []string{"", "Reset", "SetChargingProfile", "remotestoptransaction", "DROP TABLE"} {
		if ValidType(bad) {
			t.Fatalf("%q must not be allowed", bad)
		}
	}
}

func TestRedactedCopyRemovesIDTag(t *testing.T) {
	in := map[string]any{"connectorId": 1, "idTag": "SECRET-TAG"}
	out := redactedCopy(in)
	if _, ok := out["idTag"]; ok {
		t.Fatal("idTag must be removed")
	}
	if out["connectorId"] != 1 {
		t.Fatal("other fields must be kept")
	}
	if _, ok := in["idTag"]; !ok {
		t.Fatal("original map must not be modified")
	}
}
