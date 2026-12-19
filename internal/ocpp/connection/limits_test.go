package connection

import (
	"testing"
	"time"
)

func TestBucketAllowsBurstThenBlocksThenRefills(t *testing.T) {
	now := time.Unix(1000, 0)
	b := newBucket(10, 5) // 10 per second, burst 5
	for i := 0; i < 5; i++ {
		if !b.allow(now) {
			t.Fatalf("burst message %d must pass", i)
		}
	}
	if b.allow(now) {
		t.Fatal("6th immediate message must be blocked")
	}
	now = now.Add(200 * time.Millisecond) // 2 tokens wapas
	first, second := b.allow(now), b.allow(now)
	if !first || !second {
		t.Fatal("refill must allow 2 messages")
	}
	if b.allow(now) {
		t.Fatal("there is no third token yet")
	}
	now = now.Add(time.Hour) // lambi chuppi ke baad bhi burst se zyada jama nahi hota
	for i := 0; i < 5; i++ {
		if !b.allow(now) {
			t.Fatalf("message %d after a long pause must pass", i)
		}
	}
	if b.allow(now) {
		t.Fatal("tokens must be capped at the burst size")
	}
}

func TestStrikesSlideOutOfWindow(t *testing.T) {
	s := newStrikes(time.Minute, 3)
	now := time.Unix(1000, 0)
	for i := 0; i < 3; i++ {
		if s.add(now) {
			t.Fatalf("strike %d is within the limit", i+1)
		}
	}
	if !s.add(now) {
		t.Fatal("the 4th strike inside the window must exceed the limit")
	}
	if s.add(now.Add(2 * time.Minute)) {
		t.Fatal("old strikes must slide out of the window")
	}
}
