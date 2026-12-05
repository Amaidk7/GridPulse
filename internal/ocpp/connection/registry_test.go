package connection

import (
	"testing"

	"github.com/google/uuid"
)

func TestRegisterClosesOlderConnection(t *testing.T) {
	r := newRegistry()
	id := uuid.New()

	oldClosed := false
	if r.Register(id, 1, func() { oldClosed = true }) {
		t.Fatal("first registration must not replace anything")
	}
	if !r.Register(id, 2, func() {}) {
		t.Fatal("second registration must replace the first")
	}
	if !oldClosed {
		t.Fatal("older connection must be closed")
	}
}

func TestUnregisterIgnoresOldGeneration(t *testing.T) {
	r := newRegistry()
	id := uuid.New()
	r.Register(id, 1, func() {})
	r.Register(id, 2, func() {})

	r.Unregister(id, 1) // purani generation: kuch nahi hona chahiye
	if _, ok := r.m[id]; !ok {
		t.Fatal("current entry must survive unregister of an old generation")
	}
	r.Unregister(id, 2)
	if _, ok := r.m[id]; ok {
		t.Fatal("current generation should be removed")
	}
}