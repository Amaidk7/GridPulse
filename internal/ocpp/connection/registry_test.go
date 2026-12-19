package connection

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestRegisterClosesOlderConnection(t *testing.T) {
	r := newRegistry()
	id := uuid.New()

	oldClosed := false
	if r.Register(id, 1, func() { oldClosed = true }, nil) {
		t.Fatal("first registration must not replace anything")
	}
	if !r.Register(id, 2, func() {}, nil) {
		t.Fatal("second registration must replace the first")
	}
	if !oldClosed {
		t.Fatal("older connection must be closed")
	}
}

func TestUnregisterIgnoresOldGeneration(t *testing.T) {
	r := newRegistry()
	id := uuid.New()
	r.Register(id, 1, func() {}, nil)
	r.Register(id, 2, func() {}, nil)

	r.Unregister(id, 1)
	if _, ok := r.m[id]; !ok {
		t.Fatal("current entry must survive unregister of an old generation")
	}
	r.Unregister(id, 2)
	if _, ok := r.m[id]; ok {
		t.Fatal("current generation should be removed")
	}
}

func TestSendUsesCurrentConnection(t *testing.T) {
	r := newRegistry()
	id := uuid.New()

	if err := r.Send(id, []byte("x")); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("expected ErrNotConnected, got %v", err)
	}

	var got []byte
	r.Register(id, 1, func() {}, func(b []byte) error { got = b; return nil })
	if err := r.Send(id, []byte("hello")); err != nil || string(got) != "hello" {
		t.Fatalf("send failed: %v %q", err, got)
	}
	if ids := r.ConnectedIDs(); len(ids) != 1 || ids[0] != id {
		t.Fatalf("unexpected connected ids %v", ids)
	}
}

func TestSnapshotAndKick(t *testing.T) {
	r := newRegistry()
	id := uuid.New()
	closed := false

	before := time.Now()
	r.Register(id, 1, func() { closed = true }, nil)

	snap := r.Snapshot()
	since, ok := snap[id]
	if !ok || since.Before(before) || since.After(time.Now()) {
		t.Fatalf("snapshot must record when the connection opened, got %v ok=%v", since, ok)
	}

	if r.Kick(uuid.New()) {
		t.Fatal("kicking an unknown station must return false")
	}
	if !r.Kick(id) || !closed {
		t.Fatal("kick must close the station's connection")
	}
}
