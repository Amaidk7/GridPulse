package connection

import (
	"log/slog"
	"math"
	"time"

	"github.com/gorilla/websocket"

	"github.com/Amaidk7/gridpulse/internal/metrics"
)

// Ek normal charger har kuch second mein ek message bhejta hai. 20/sec se upar sach mein asaamanya hai.
const (
	messageRate        = 20.0
	messageBurst       = 60
	invalidFrameLimit  = 10
	invalidFrameWindow = time.Minute
)

// bucket token-bucket rate limiter hai (time bahar se aata hai, taaki test mein asli ghadi na chahiye).
type bucket struct {
	tokens, max, rate float64
	last              time.Time
}

func newBucket(rate float64, burst int) *bucket {
	return &bucket{tokens: float64(burst), max: float64(burst), rate: rate}
}

func (b *bucket) allow(now time.Time) bool {
	if !b.last.IsZero() {
		b.tokens = math.Min(b.max, b.tokens+now.Sub(b.last).Seconds()*b.rate)
	}
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// strikes pichhle `window` mein kitni galtiyan hui, ginta hai.
type strikes struct {
	window time.Duration
	limit  int
	times  []time.Time
}

func newStrikes(window time.Duration, limit int) *strikes {
	return &strikes{window: window, limit: limit}
}

// add ek galti darj karta hai; true lautata hai jab hadd paar ho gayi.
func (s *strikes) add(now time.Time) bool {
	cut := now.Add(-s.window)
	kept := s.times[:0]
	for _, t := range s.times {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	s.times = append(kept, now)
	return len(s.times) > s.limit
}

// closeForPolicy station ko sahi close code ke saath hataata hai aur wajah metrics mein likhta hai.
func (s *Server) closeForPolicy(log *slog.Logger, conn *websocket.Conn, endReason *string, code int, reason, text string) {
	metrics.OCPPPolicyCloses.WithLabelValues(reason).Inc()
	log.Warn("closing connection: policy violation", "reason", reason)
	_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, text), time.Now().Add(time.Second))
	*endReason = "policy: " + reason
}
