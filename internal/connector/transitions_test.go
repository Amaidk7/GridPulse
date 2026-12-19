package connector

import "testing"

func TestCheckTransition(t *testing.T) {
	cases := []struct {
		from, to string
		expected bool
		wantErr  bool
	}{
		{"Available", "Preparing", true, false},
		{"Preparing", "Charging", true, false},
		{"Charging", "Finishing", true, false},
		{"Finishing", "Available", true, false},
		{"Charging", "Faulted", true, false},
		{"Preparing", "Unavailable", true, false},
		{"", "Available", true, false},
		{"Available", "Available", true, false},
		{"Available", "SuspendedEV", false, false}, // unexpected, lekin error nahi
		{"Faulted", "Charging", false, false},
		{"Available", "Flying", false, true}, // unknown status
	}
	for _, c := range cases {
		got, err := CheckTransition(c.from, c.to)
		if (err != nil) != c.wantErr {
			t.Errorf("%s->%s: err=%v wantErr=%v", c.from, c.to, err, c.wantErr)
			continue
		}
		if err == nil && got != c.expected {
			t.Errorf("%s->%s: expected=%v got=%v", c.from, c.to, c.expected, got)
		}
	}
}
