package connection

import (
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"
)

var ErrNotConnected = errors.New("station is not connected to this gateway")

type entry struct {
	gen     int64
	closeFn func()
	send    func([]byte) error
	since   time.Time // ye connection kab khula
}

type registry struct {
	mu sync.Mutex
	m  map[uuid.UUID]entry
}

func newRegistry() *registry { return &registry{m: make(map[uuid.UUID]entry)} }

func (r *registry) Register(id uuid.UUID, gen int64, closeFn func(), send func([]byte) error) (replaced bool) {
	r.mu.Lock()
	old, ok := r.m[id]
	r.m[id] = entry{gen: gen, closeFn: closeFn, send: send, since: time.Now()}
	r.mu.Unlock()
	if ok {
		old.closeFn()
	}
	return ok
}

func (r *registry) Unregister(id uuid.UUID, gen int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e, ok := r.m[id]; ok && e.gen == gen {
		delete(r.m, id)
	}
}

func (r *registry) Send(id uuid.UUID, data []byte) error {
	r.mu.Lock()
	e, ok := r.m[id]
	r.mu.Unlock()
	if !ok {
		return ErrNotConnected
	}
	return e.send(data)
}

func (r *registry) ConnectedIDs() []uuid.UUID {
	r.mu.Lock()
	defer r.mu.Unlock()
	ids := make([]uuid.UUID, 0, len(r.m))
	for id := range r.m {
		ids = append(ids, id)
	}
	return ids
}

// Snapshot: abhi connected stations aur unke connect hone ka time.
func (r *registry) Snapshot() map[uuid.UUID]time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[uuid.UUID]time.Time, len(r.m))
	for id, e := range r.m {
		out[id] = e.since
	}
	return out
}

// Kick station ka current connection band karta hai.
func (r *registry) Kick(id uuid.UUID) bool {
	r.mu.Lock()
	e, ok := r.m[id]
	r.mu.Unlock()
	if ok {
		e.closeFn()
	}
	return ok
}
