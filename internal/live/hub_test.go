package live

import (
	"testing"
	"time"
)

func TestPublishOnlyReachesMatchingTenant(t *testing.T) {
	h := NewHub()
	a, b := h.subscribe("tenant-a"), h.subscribe("tenant-b")

	h.Publish(Message{Event: "X", Tenant: "tenant-a", Data: []byte(`{"n":1}`)})

	select {
	case m := <-a.ch:
		if m.Event != "X" {
			t.Fatalf("unexpected event %q", m.Event)
		}
	case <-time.After(time.Second):
		t.Fatal("tenant A did not receive its own event")
	}
	select {
	case <-b.ch:
		t.Fatal("tenant B must NOT receive tenant A's event")
	case <-time.After(100 * time.Millisecond):
	}
}

func TestMessageWithoutTenantReachesNobody(t *testing.T) {
	h := NewHub()
	c := h.subscribe("tenant-a")
	h.Publish(Message{Event: "X", Tenant: "", Data: []byte(`{}`)})
	select {
	case <-c.ch:
		t.Fatal("an event with no tenant must be delivered to nobody")
	case <-time.After(100 * time.Millisecond):
	}
}

// Dheema client disconnect hona chahiye, tez client chalta rehna chahiye.
func TestSlowClientIsDroppedOthersKeepWorking(t *testing.T) {
	h := NewHub()
	slow := h.subscribe("t1") // kabhi nahi padhega
	fast := h.subscribe("t1")

	got := make(chan int, 1)
	go func() {
		n := 0
		for range fast.ch {
			n++
		}
		got <- n
	}()

	total := clientBuffer + 10
	for i := 0; i < total; i++ {
		h.Publish(Message{Event: "E", Tenant: "t1"})
		time.Sleep(time.Millisecond)
	}

	n := 0
loop:
	for {
		select {
		case _, open := <-slow.ch:
			if !open {
				break loop
			}
			n++
		case <-time.After(time.Second):
			t.Fatal("slow client was never disconnected")
		}
	}
	if n != clientBuffer {
		t.Fatalf("slow client should get exactly %d messages before the drop, got %d", clientBuffer, n)
	}
	if h.ClientCount() != 1 {
		t.Fatalf("only the fast client should remain, have %d", h.ClientCount())
	}

	h.Close()
	select {
	case n := <-got:
		if n != total {
			t.Fatalf("fast client should get every message (%d), got %d", total, n)
		}
	case <-time.After(time.Second):
		t.Fatal("fast client did not finish after Close")
	}
}

func TestCloseDisconnectsClients(t *testing.T) {
	h := NewHub()
	c := h.subscribe("t1")
	h.Close()
	if _, open := <-c.ch; open {
		t.Fatal("channel must be closed after Hub.Close")
	}
	late := h.subscribe("t1")
	if _, open := <-late.ch; open {
		t.Fatal("subscribing after close must give a closed channel")
	}
}
