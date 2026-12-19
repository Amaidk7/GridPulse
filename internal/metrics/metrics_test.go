package metrics

import (
	"fmt"
	"testing"
)

func TestActionLabelIsBounded(t *testing.T) {
	for a := range knownActions {
		if ActionLabel(a) != a {
			t.Fatalf("known action %q must keep its name", a)
		}
	}
	// Ek charger 10,000 alag-alag nakli action bheje: label ke naam phir bhi gine-chune rahne chahiye
	seen := map[string]bool{}
	for i := 0; i < 10_000; i++ {
		seen[ActionLabel(fmt.Sprintf("Evil%dAction", i))] = true
	}
	if len(seen) != 1 || !seen["other"] {
		t.Fatalf("unknown actions must all collapse into 'other', got %d distinct labels", len(seen))
	}
}
