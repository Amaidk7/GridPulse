package smartcharging

import (
	"errors"
	"fmt"
	"sort"
)

type Policy string

const (
	PolicyEqualShare Policy = "equal_share"
	PolicyPriority   Policy = "priority"
)

func ValidPolicy(p string) bool {
	return p == string(PolicyEqualShare) || p == string(PolicyPriority)
}

// Constrained ki wajah (API aur events mein dikhti hai)
const (
	ReasonBelowMinimum = "site_capacity_below_minimum_rate" // minimum rate bhi fit nahi hua, session ko 0 mila
	ReasonShared       = "site_capacity_shared"             // chal raha hai, par maangne se kam mila
)

const MaxPriority = 1000

// Demand ek active session ki maang. Saari power WATTS mein (integer), float nahi.
type Demand struct {
	ID         string
	RequestedW int64 // min(vehicle_limit, charger_limit)
	MinW       int64 // isse kam par charging nahi hoti (0 ya MinW..RequestedW hi allowed)
	Priority   int   // 1..MaxPriority, sirf priority policy mein use hota hai
}

type Allocation struct {
	ID          string
	RequestedW  int64
	AllocatedW  int64
	Constrained bool   // AllocatedW < RequestedW
	Reason      string // constrained ho to wajah
}

type Result struct {
	AvailableW  int64
	AllocatedW  int64
	Allocations []Allocation // input demands ke order mein
}

var ErrInvariant = errors.New("smart charging invariant violated")

// Allocate available power ko demands mein baantta hai.
//
// Order ka matlab: priority policy mein jab sab ka minimum fit na ho to pehle ooncha
// priority, barabar ho to input mein jo pehle hai. Equal-share mein sirf input order.
// Isliye caller ko demands session ke start time ke hisaab se sort karke dene chahiye.
func Allocate(availableW int64, demands []Demand, policy Policy) (Result, error) {
	if !ValidPolicy(string(policy)) {
		return Result{}, fmt.Errorf("unknown policy %q", policy)
	}
	if availableW < 0 {
		availableW = 0
	}

	n := len(demands)
	req := make([]int64, n)
	minW := make([]int64, n)
	weight := make([]int64, n)
	for i, d := range demands {
		if d.RequestedW < 0 || d.MinW < 0 {
			return Result{}, fmt.Errorf("demand %q: negative power", d.ID)
		}
		req[i] = d.RequestedW
		minW[i] = min64(d.MinW, d.RequestedW)
		weight[i] = 1
		if policy == PolicyPriority {
			if d.Priority < 1 || d.Priority > MaxPriority {
				return Result{}, fmt.Errorf("demand %q: priority must be 1..%d", d.ID, MaxPriority)
			}
			weight[i] = int64(d.Priority)
		}
	}

	// Processing order (stable: barabar weight mein input order bacha rehta hai)
	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	if policy == PolicyPriority {
		sort.SliceStable(order, func(a, b int) bool { return weight[order[a]] > weight[order[b]] })
	}

	alloc := make([]int64, n)
	admitted := make([]bool, n)
	remaining := availableW

	// Phase 1: har session ko uska minimum do (jitne fit hon). Beech mein koi fail ho to
	// rukte nahi: aage ka chhota minimum wala session fit ho sakta hai.
	for _, i := range order {
		if req[i] == 0 {
			admitted[i] = true // kuch maang hi nahi raha
			continue
		}
		if minW[i] <= remaining {
			admitted[i] = true
			alloc[i] = minW[i]
			remaining -= minW[i]
		}
	}

	// Phase 2: bacha hua power weight ke hisaab se baanto, request par cap karo,
	// cap se bacha power dobara baanto (water-filling).
	maxIter := 4*n + 64 // safety: kabhi infinite loop nahi (invariant phir bhi safe rehta hai)
	for iter := 0; remaining > 0 && iter < maxIter; iter++ {
		var active []int
		var totalWeight int64
		for _, i := range order {
			if admitted[i] && alloc[i] < req[i] {
				active = append(active, i)
				totalWeight += weight[i]
			}
		}
		if len(active) == 0 {
			break
		}

		var distributed int64
		for _, i := range active {
			share := remaining * weight[i] / totalWeight // integer floor
			give := min64(share, req[i]-alloc[i])
			alloc[i] += give
			distributed += give
		}
		remaining -= distributed

		if distributed == 0 {
			// Floor ki wajah se sab ke share 0 aaye par thoda power bacha hai:
			// 1 W ek ek karke baanto (ooncha weight pehle). Isse ek bhi watt waste nahi hota.
			for _, i := range active {
				if remaining == 0 {
					break
				}
				alloc[i]++
				remaining--
			}
		}
	}

	res := Result{AvailableW: availableW, Allocations: make([]Allocation, n)}
	for i, d := range demands {
		a := Allocation{ID: d.ID, RequestedW: req[i], AllocatedW: alloc[i]}
		switch {
		case req[i] == 0:
			// kuch maanga hi nahi, constrained nahi
		case !admitted[i]:
			a.Constrained, a.Reason = true, ReasonBelowMinimum
		case alloc[i] < req[i]:
			a.Constrained, a.Reason = true, ReasonShared
		}
		res.Allocations[i] = a
		res.AllocatedW += alloc[i]
	}

	// PDF step 5: verify. Fail hua to koi allocation return nahi hota.
	if err := CheckInvariants(availableW, demands, res); err != nil {
		return Result{}, err
	}
	return res, nil
}

// CheckInvariants wo rules jo kabhi nahi tootne chahiye:
//  1. sum(allocation) <= available (sabse zaroori)
//  2. 0 <= allocation <= request
//  3. allocation ya to 0 hai ya kam se kam minimum rate
func CheckInvariants(availableW int64, demands []Demand, res Result) error {
	if availableW < 0 {
		availableW = 0
	}
	if len(res.Allocations) != len(demands) {
		return fmt.Errorf("%w: allocation count %d != demand count %d", ErrInvariant, len(res.Allocations), len(demands))
	}
	var total int64
	for i, a := range res.Allocations {
		d := demands[i]
		if a.AllocatedW < 0 || a.AllocatedW > d.RequestedW {
			return fmt.Errorf("%w: %q got %d W but requested %d W", ErrInvariant, d.ID, a.AllocatedW, d.RequestedW)
		}
		if a.AllocatedW != 0 && a.AllocatedW < min64(d.MinW, d.RequestedW) {
			return fmt.Errorf("%w: %q got %d W, below its minimum rate", ErrInvariant, d.ID, a.AllocatedW)
		}
		total += a.AllocatedW
	}
	if total > availableW {
		return fmt.Errorf("%w: allocated %d W exceeds available %d W", ErrInvariant, total, availableW)
	}
	if total != res.AllocatedW {
		return fmt.Errorf("%w: reported total %d W != actual total %d W", ErrInvariant, res.AllocatedW, total)
	}
	return nil
}

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}
