package smartcharging

import (
	"fmt"
	"math"
	"math/rand"
	"reflect"
	"testing"
)

func uniform(n int, reqW, minW int64, prio int) []Demand {
	d := make([]Demand, n)
	for i := range d {
		d[i] = Demand{ID: fmt.Sprintf("s%d", i), RequestedW: reqW, MinW: minW, Priority: prio}
	}
	return d
}

// ---------- Udaharan ----------

func TestEqualShareThreeSessions(t *testing.T) {
	res, err := Allocate(30_000, uniform(3, 22_000, 4_200, 1), PolicyEqualShare)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range res.Allocations {
		if a.AllocatedW != 10_000 || !a.Constrained || a.Reason != ReasonShared {
			t.Fatalf("expected 10 kW shared each, got %+v", a)
		}
	}
	if res.AllocatedW != 30_000 {
		t.Fatalf("total %d", res.AllocatedW)
	}
}

func TestMinimumsDoNotFit(t *testing.T) {
	// 8 x 4.2 kW = 33.6 kW > 30 kW: sirf 7 sessions chalenge, 8th ko 0 aur wajah
	res, err := Allocate(30_000, uniform(8, 22_000, 4_200, 1), PolicyEqualShare)
	if err != nil {
		t.Fatal(err)
	}
	if res.AllocatedW != 30_000 {
		t.Fatalf("every watt should be used, got %d", res.AllocatedW)
	}
	last := res.Allocations[7]
	if last.AllocatedW != 0 || !last.Constrained || last.Reason != ReasonBelowMinimum {
		t.Fatalf("8th session must be constrained below minimum, got %+v", last)
	}
	for i := 0; i < 7; i++ {
		if res.Allocations[i].AllocatedW < 4_200 {
			t.Fatalf("session %d below minimum: %+v", i, res.Allocations[i])
		}
	}
}

func TestPriorityWeights(t *testing.T) {
	demands := []Demand{
		{ID: "normal-1", RequestedW: 22_000, MinW: 4_200, Priority: 1},
		{ID: "normal-2", RequestedW: 22_000, MinW: 4_200, Priority: 1},
		{ID: "vip-1", RequestedW: 22_000, MinW: 4_200, Priority: 5},
		{ID: "vip-2", RequestedW: 22_000, MinW: 4_200, Priority: 5},
	}
	// mins = 16.8 kW, bacha 13.2 kW, weights 1:1:5:5 -> 1.1 / 1.1 / 5.5 / 5.5 kW extra
	res, err := Allocate(30_000, demands, PolicyPriority)
	if err != nil {
		t.Fatal(err)
	}
	want := []int64{5_300, 5_300, 9_700, 9_700}
	for i, a := range res.Allocations {
		if a.AllocatedW != want[i] {
			t.Fatalf("%s: got %d want %d", a.ID, a.AllocatedW, want[i])
		}
	}
}

func TestEverythingFitsNoConstraint(t *testing.T) {
	res, err := Allocate(100_000, uniform(2, 22_000, 4_200, 1), PolicyEqualShare)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range res.Allocations {
		if a.AllocatedW != 22_000 || a.Constrained {
			t.Fatalf("expected full request, got %+v", a)
		}
	}
	if res.AllocatedW != 44_000 {
		t.Fatalf("total %d", res.AllocatedW)
	}
}

func TestZeroCapacity(t *testing.T) {
	res, err := Allocate(0, uniform(3, 22_000, 4_200, 1), PolicyEqualShare)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range res.Allocations {
		if a.AllocatedW != 0 || !a.Constrained || a.Reason != ReasonBelowMinimum {
			t.Fatalf("expected 0 W, below-minimum, got %+v", a)
		}
	}
}

func TestInvalidInput(t *testing.T) {
	if _, err := Allocate(1000, uniform(1, 100, 0, 1), Policy("nonsense")); err == nil {
		t.Fatal("unknown policy must fail")
	}
	if _, err := Allocate(1000, []Demand{{ID: "x", RequestedW: -1}}, PolicyEqualShare); err == nil {
		t.Fatal("negative demand must fail")
	}
	if _, err := Allocate(1000, []Demand{{ID: "x", RequestedW: 100, Priority: 0}}, PolicyPriority); err == nil {
		t.Fatal("priority 0 must fail under the priority policy")
	}
	if res, err := Allocate(-5, uniform(1, 100, 0, 1), PolicyEqualShare); err != nil || res.AllocatedW != 0 {
		t.Fatal("negative capacity is treated as zero")
	}
}

// ---------- Property tests ----------

func randomCase(r *rand.Rand) (int64, []Demand, Policy) {
	n := r.Intn(41) // 0..40 sessions
	available := int64(r.Intn(300_001))
	demands := make([]Demand, n)
	for i := range demands {
		demands[i] = Demand{
			ID:         fmt.Sprintf("d%d", i),
			RequestedW: int64(r.Intn(30_001)),
			MinW:       int64(r.Intn(9_000)), // kabhi kabhi request se bhi bada: allocator clamp karta hai
			Priority:   1 + r.Intn(10),
		}
	}
	policy := PolicyEqualShare
	if r.Intn(2) == 0 {
		policy = PolicyPriority
	}
	return available, demands, policy
}

func TestPropertyInvariants(t *testing.T) {
	r := rand.New(rand.NewSource(42))
	for iter := 0; iter < 30_000; iter++ {
		available, demands, policy := randomCase(r)

		res, err := Allocate(available, demands, policy)
		if err != nil {
			t.Fatalf("iter %d: unexpected error: %v", iter, err)
		}
		// 1) sum <= available, 0 <= alloc <= request, alloc 0 ya >= minimum
		if err := CheckInvariants(available, demands, res); err != nil {
			t.Fatalf("iter %d (%s, available %d): %v", iter, policy, available, err)
		}
		// 2) deterministic
		res2, _ := Allocate(available, demands, policy)
		if !reflect.DeepEqual(res, res2) {
			t.Fatalf("iter %d: same input gave different output", iter)
		}

		leftover := available - res.AllocatedW
		for i, a := range res.Allocations {
			d := demands[i]
			eff := min64(d.MinW, d.RequestedW)

			// 3) constrained flag sahi hai aur wajah batati hai
			if a.Constrained != (a.AllocatedW < d.RequestedW) {
				t.Fatalf("iter %d: constrained flag wrong for %+v (request %d)", iter, a, d.RequestedW)
			}
			if a.Constrained && a.Reason == "" {
				t.Fatalf("iter %d: constrained without a reason: %+v", iter, a)
			}

			// 4) koi power waste nahi: bacha hai to ya sab apni maang par hain,
			//    ya jo bahar hain unka minimum bacha hua power se bada hai
			if leftover > 0 && d.RequestedW > 0 {
				admitted := a.AllocatedW > 0 || eff == 0
				if admitted && a.AllocatedW != d.RequestedW {
					t.Fatalf("iter %d: %d W unused but %q is below its request", iter, leftover, d.ID)
				}
				if !admitted && eff <= leftover {
					t.Fatalf("iter %d: %d W unused but %q (min %d) was turned away", iter, leftover, d.ID, eff)
				}
			}
		}
	}
}

func TestPropertyEqualShareIsFair(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	for iter := 0; iter < 10_000; iter++ {
		n := 1 + r.Intn(30)
		demands := make([]Demand, n)
		for i := range demands {
			demands[i] = Demand{ID: fmt.Sprintf("d%d", i), RequestedW: int64(r.Intn(30_001)), MinW: 0, Priority: 1}
		}
		available := int64(r.Intn(200_001))
		res, err := Allocate(available, demands, PolicyEqualShare)
		if err != nil {
			t.Fatal(err)
		}
		lo, hi := int64(math.MaxInt64), int64(-1)
		for i, a := range res.Allocations {
			if a.AllocatedW < demands[i].RequestedW { // jo apni maang tak nahi pahunche
				lo, hi = min64(lo, a.AllocatedW), maxInt64(hi, a.AllocatedW)
			}
		}
		if hi >= 0 && hi-lo > 1 {
			t.Fatalf("iter %d: unequal shares among uncapped sessions: %d..%d", iter, lo, hi)
		}
	}
}

func TestPropertyHigherPriorityNeverGetsLess(t *testing.T) {
	r := rand.New(rand.NewSource(99))
	for iter := 0; iter < 10_000; iter++ {
		n := 2 + r.Intn(14)
		reqW := int64(1_000 + r.Intn(25_000))
		demands := make([]Demand, n)
		for i := range demands {
			demands[i] = Demand{ID: fmt.Sprintf("d%d", i), RequestedW: reqW, MinW: 0, Priority: 1 + r.Intn(10)}
		}
		res, err := Allocate(int64(r.Intn(200_001)), demands, PolicyPriority)
		if err != nil {
			t.Fatal(err)
		}
		for i := range demands {
			for j := range demands {
				if demands[i].Priority > demands[j].Priority &&
					res.Allocations[i].AllocatedW < res.Allocations[j].AllocatedW {
					t.Fatalf("iter %d: priority %d got %d W, less than priority %d with %d W",
						iter, demands[i].Priority, res.Allocations[i].AllocatedW,
						demands[j].Priority, res.Allocations[j].AllocatedW)
				}
			}
		}
	}
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// ---------- Fuzz ----------
// Normal `go test` sirf neeche ke seeds chalata hai. Asli fuzzing:
//   go test ./internal/smartcharging -fuzz=FuzzAllocate -fuzztime=30s

func FuzzAllocate(f *testing.F) {
	f.Add(int64(30_000), []byte{110, 105, 0, 110, 105, 1, 110, 105, 2})
	f.Add(int64(0), []byte{})
	f.Add(int64(1<<40), []byte{255, 255, 9})
	f.Fuzz(func(t *testing.T, available int64, data []byte) {
		if available > 1<<40 {
			available %= 1 << 40
		}
		var demands []Demand
		for i := 0; i+2 < len(data) && len(demands) < 64; i += 3 {
			demands = append(demands, Demand{
				ID:         "x",
				RequestedW: int64(data[i]) * 200,
				MinW:       int64(data[i+1]) * 40,
				Priority:   int(data[i+2])%10 + 1,
			})
		}
		policy := PolicyEqualShare
		if available&1 == 1 {
			policy = PolicyPriority
		}
		res, err := Allocate(available, demands, policy)
		if err != nil {
			t.Fatal(err)
		}
		if err := CheckInvariants(available, demands, res); err != nil {
			t.Fatal(err)
		}
	})
}
