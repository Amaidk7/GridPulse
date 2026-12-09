package worker

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestBackoffBounds(t *testing.T) {
	for attempt := 1; attempt <= 20; attempt++ {
		d := backoff(attempt)
		if d < 500*time.Millisecond || d > 20*time.Second {
			t.Fatalf("attempt %d: backoff %v out of range", attempt, d)
		}
	}
	if backoff(1) >= backoff(6) {
		t.Fatal("backoff should grow with attempts")
	}
}

func TestPermanentErrorDetected(t *testing.T) {
	err := fmt.Errorf("wrapped: %w", PermanentError{Err: errors.New("bad json")})
	var perm PermanentError
	if !errors.As(err, &perm) {
		t.Fatal("PermanentError must be detectable through wrapping")
	}
	if errors.As(errors.New("db down"), &perm) {
		t.Fatal("ordinary errors must not be permanent")
	}
}
