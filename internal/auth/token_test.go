package auth

import "testing"

func TestTokenIsRandomAndOnlyHashIsStored(t *testing.T) {
	a, ha, err := NewToken()
	if err != nil {
		t.Fatal(err)
	}
	b, hb, _ := NewToken()
	if a == b || ha == hb {
		t.Fatal("tokens must be unique")
	}
	if len(a) < 40 {
		t.Fatalf("token too short: %d", len(a))
	}
	if ha == a || len(ha) != 64 {
		t.Fatalf("stored value must be a 64-hex SHA-256 digest, not the token: %q", ha)
	}
	if HashToken(a) != ha {
		t.Fatal("hash must be deterministic")
	}
}
