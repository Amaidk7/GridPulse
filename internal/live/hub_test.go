package live

import (
	"testing"
	"time"
)

func TestPublishReachesAllClients(t *testing.T) {
	h := NewHub()
	a, b := h.subscribe(), h.subscribe()
	h.Publish(Message{Event: "X", Data: []byte(`{"n":1}`)})
	for _, ch := range []chan Message{a, b} {
		select {
		case m := <-ch:
			if m.Event != "X" {
				t.Fatalf("unexpected event %q", m.Event)
			}
		case <-time.After(time.Second):
			t.Fatal("client did not receive the message")
		}
	}
}

// Dheema client (jo padhta hi nahi) disconnect hona chahiye, tez client chalta rehna chahiye.
func TestSlowClientIsDroppedOthersKeepWorking(t *testing.T) {
	h := NewHub()
	slow := h.subscribe() // kabhi nahi padhega
	fast := h.subscribe()

	got := make(chan int, 1)
	go func() {
		n := 0
		for range fast {
			n++
		}
		got <- n
	}()

	total := clientBuffer + 10
	for i := 0; i < total; i++ {
		h.Publish(Message{Event: "E"})
		time.Sleep(time.Millisecond) // tez client ko padhne ka mauka
	}

	// slow ko exactly buffer jitne messages mile aur phir wo band ho gaya
	n := 0
loop:
	for {
		select {
		case _, open := <-slow:
			if !open {
				break loop
			}
			n++
		case <-time.After(time.Second):
			t.Fatal("slow client was never disconnected")
		}
	}
	if n != clientBuffer {
		t.Fatalf("slow client should have received exactly %d messages before the drop, got %d", clientBuffer, n)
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
	ch := h.subscribe()
	h.Close()
	if _, open := <-ch; open {
		t.Fatal("channel must be closed after Hub.Close")
	}
	if late := h.subscribe(); late == nil {
		t.Fatal("subscribe after close must still return a (closed) channel")
	}
}