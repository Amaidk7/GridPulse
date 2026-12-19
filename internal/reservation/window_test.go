package reservation

import (
	"math/rand"
	"testing"
	"time"
)

var base = time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)

func at(min int) time.Time { return base.Add(time.Duration(min) * time.Minute) }

func TestValidateWindow(t *testing.T) {
	now := at(0)
	cases := []struct {
		name       string
		start, end time.Time
		wantCode   string
	}{
		{"ok", at(10), at(70), ""},
		{"back to back start is fine", at(1), at(61), ""},
		{"end before start", at(70), at(10), "end_before_start"},
		{"zero length", at(10), at(10), "end_before_start"},
		{"start in the past", at(-5), at(55), "start_in_past"},
		{"start exactly now", at(0), at(60), "start_in_past"},
		{"too short", at(10), at(10).Add(30 * time.Second), "too_short"},
		{"too long", at(10), at(10 + 5*60), "too_long"},
		{"too far ahead", at(31 * 24 * 60), at(31*24*60 + 60), "too_far_ahead"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := ValidateWindow(now, c.start, c.end)
			switch {
			case c.wantCode == "" && got != nil:
				t.Fatalf("expected ok, got %+v", got)
			case c.wantCode != "" && (got == nil || got.Code != c.wantCode):
				t.Fatalf("expected %s, got %+v", c.wantCode, got)
			}
		})
	}
}

func TestFreeWindowsExamples(t *testing.T) {
	// range 0..300, busy 60..120 aur 120..180 (back-to-back) => free 0..60 aur 180..300
	got := FreeWindows(at(0), at(300), []Window{{at(120), at(180)}, {at(60), at(120)}})
	want := []Window{{at(0), at(60)}, {at(180), at(300)}}
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for i := range want {
		if !got[i].Start.Equal(want[i].Start) || !got[i].End.Equal(want[i].End) {
			t.Fatalf("got %v want %v", got, want)
		}
	}

	if f := FreeWindows(at(0), at(100), nil); len(f) != 1 || !f[0].Start.Equal(at(0)) || !f[0].End.Equal(at(100)) {
		t.Fatalf("empty busy list should leave the whole range free, got %v", f)
	}
	if f := FreeWindows(at(0), at(100), []Window{{at(-50), at(200)}}); len(f) != 0 {
		t.Fatalf("fully covered range should have no free windows, got %v", f)
	}
	if f := FreeWindows(at(100), at(100), nil); f != nil {
		t.Fatalf("empty range should return nil, got %v", f)
	}
}

// Property test: minute-by-minute brute force se compare
func TestFreeWindowsProperty(t *testing.T) {
	r := rand.New(rand.NewSource(5))
	for iter := 0; iter < 5000; iter++ {
		from := r.Intn(60)
		to := from + 1 + r.Intn(80)

		var busy []Window
		covered := make(map[int]bool)
		for k := r.Intn(6); k > 0; k-- {
			s := r.Intn(130) - 10
			e := s + 1 + r.Intn(40)
			busy = append(busy, Window{at(s), at(e)})
			for m := s; m < e; m++ {
				covered[m] = true
			}
		}

		got := FreeWindows(at(from), at(to), busy)

		freeMinutes := make(map[int]bool)
		prevEnd := at(from)
		for i, w := range got {
			if !w.End.After(w.Start) {
				t.Fatalf("iter %d: empty or negative window %v", iter, w)
			}
			if w.Start.Before(at(from)) || w.End.After(at(to)) {
				t.Fatalf("iter %d: window %v outside range", iter, w)
			}
			if i > 0 && w.Start.Before(prevEnd) {
				t.Fatalf("iter %d: windows overlap or are unsorted", iter)
			}
			prevEnd = w.End
			for m := int(w.Start.Sub(base) / time.Minute); m < int(w.End.Sub(base)/time.Minute); m++ {
				freeMinutes[m] = true
			}
		}
		for m := from; m < to; m++ {
			if freeMinutes[m] == covered[m] {
				t.Fatalf("iter %d: minute %d: free=%v but busy=%v", iter, m, freeMinutes[m], covered[m])
			}
		}
	}
}
