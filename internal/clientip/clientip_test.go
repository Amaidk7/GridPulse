package clientip

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func req(remote string, xff ...string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = remote
	for _, v := range xff {
		r.Header.Add("X-Forwarded-For", v)
	}
	return r
}

func TestFrom(t *testing.T) {
	cases := []struct {
		name    string
		trusted string
		remote  string
		xff     []string
		want    string
	}{
		{"no trusted proxies: header ignored", "", "203.0.113.7:5000", []string{"1.2.3.4"}, "203.0.113.7"},
		{"untrusted peer cannot spoof", "10.0.0.0/8", "203.0.113.7:5000", []string{"1.2.3.4"}, "203.0.113.7"},
		{"trusted proxy, real client", "10.0.0.0/8", "10.0.0.5:5000", []string{"203.0.113.9"}, "203.0.113.9"},
		{"fake entry added by the client is ignored", "10.0.0.0/8", "10.0.0.5:5000", []string{"6.6.6.6, 203.0.113.9"}, "203.0.113.9"},
		{"two trusted proxies in the chain", "10.0.0.0/8", "10.0.0.7:5000", []string{"203.0.113.9, 10.0.0.5"}, "203.0.113.9"},
		{"header split over two lines", "10.0.0.0/8", "10.0.0.7:5000", []string{"6.6.6.6", "203.0.113.9, 10.0.0.5"}, "203.0.113.9"},
		{"garbage header: none of it is trusted", "10.0.0.0/8", "10.0.0.5:5000", []string{"not-an-ip"}, "10.0.0.5"},
		{"trusted peer without header", "10.0.0.0/8", "10.0.0.5:5000", nil, "10.0.0.5"},
		{"ipv6 client", "10.0.0.0/8", "10.0.0.5:5000", []string{"2001:db8::1"}, "2001:db8::1"},
		{"ipv4-mapped ipv6 peer still matches", "10.0.0.0/8", "[::ffff:10.0.0.5]:5000", []string{"203.0.113.9"}, "203.0.113.9"},
		{"single proxy IP (no CIDR)", "192.168.1.10", "192.168.1.10:1", []string{"203.0.113.9"}, "203.0.113.9"},
		{"only the exact proxy is trusted, a neighbour is not", "192.168.1.10", "192.168.1.11:1", []string{"6.6.6.6"}, "192.168.1.11"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, err := NewResolver(c.trusted)
			if err != nil {
				t.Fatal(err)
			}
			if got := r.From(req(c.remote, c.xff...)); got != c.want {
				t.Fatalf("got %s, want %s", got, c.want)
			}
		})
	}
}

func TestNewResolverRejectsGarbage(t *testing.T) {
	if _, err := NewResolver("10.0.0.0/8, nonsense"); err == nil {
		t.Fatal("an invalid entry must be rejected, not silently skipped")
	}
	if _, err := NewResolver(""); err != nil {
		t.Fatalf("an empty list is valid (trust nobody): %v", err)
	}
}
