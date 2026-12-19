// Package clientip proxy ke peeche se asli client IP nikalta hai, spoofing se bachte hue.
package clientip

import (
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync"
)

type Resolver struct{ trusted []netip.Prefix }

// NewResolver "10.77.0.10, 192.168.0.0/16" jaisi list leta hai (IP ya CIDR).
// Khali list = koi proxy trusted nahi: X-Forwarded-For poori tarah ignore hota hai.
func NewResolver(list string) (*Resolver, error) {
	r := &Resolver{}
	for _, part := range strings.Split(list, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if !strings.Contains(part, "/") {
			addr, err := netip.ParseAddr(part)
			if err != nil {
				return nil, fmt.Errorf("trusted proxy %q: %w", part, err)
			}
			part = netip.PrefixFrom(addr.Unmap(), addr.Unmap().BitLen()).String()
		}
		p, err := netip.ParsePrefix(part)
		if err != nil {
			return nil, fmt.Errorf("trusted proxy %q: %w", part, err)
		}
		r.trusted = append(r.trusted, p.Masked())
	}
	return r, nil
}

func (r *Resolver) isTrusted(a netip.Addr) bool {
	a = a.Unmap()
	for _, p := range r.trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

func peerAddr(remote string) (netip.Addr, bool) {
	if ap, err := netip.ParseAddrPort(remote); err == nil {
		return ap.Addr().WithZone("").Unmap(), true
	}
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	a, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, false
	}
	return a.WithZone("").Unmap(), true
}

// From client ka IP deta hai.
//   - Seedha connection trusted proxy se nahi aaya  -> connection ka apna IP (header jhootha ho sakta hai).
//   - Trusted proxy se aaya -> X-Forwarded-For ko daayen se baayen padho; pehla UNtrusted IP client hai.
//   - Header mein kachra mile -> poora header ignore, proxy ka IP (jhooth se behtar hai ek hi IP).
func (r *Resolver) From(req *http.Request) string {
	peer, ok := peerAddr(req.RemoteAddr)
	if !ok {
		return req.RemoteAddr
	}
	if len(r.trusted) == 0 || !r.isTrusted(peer) {
		return peer.String()
	}
	var hops []string
	for _, v := range req.Header.Values("X-Forwarded-For") {
		hops = append(hops, strings.Split(v, ",")...)
	}
	for i := len(hops) - 1; i >= 0; i-- {
		a, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			return peer.String()
		}
		a = a.WithZone("").Unmap()
		if !r.isTrusted(a) {
			return a.String()
		}
	}
	return peer.String()
}

var (
	once sync.Once
	def  = &Resolver{}
)

// From process-wide resolver use karta hai: TRUSTED_PROXIES env variable se (pehli request par ek baar).
// Galat value ho to koi proxy trusted nahi maana jata (fail closed: spoofing nahi ho sakti).
func From(req *http.Request) string {
	once.Do(func() {
		r, err := NewResolver(os.Getenv("TRUSTED_PROXIES"))
		if err != nil {
			slog.Error("TRUSTED_PROXIES is invalid: trusting no proxy, X-Forwarded-For is ignored", "err", err)
			return
		}
		def = r
	})
	return def.From(req)
}
