package connection

import (
	"errors"
	"sync"

	"github.com/google/uuid"
)

var ErrNotConnected = errors.New("station is not connected to this gateway")

type entry struct {
	gen     int64
	closeFn func()
	send    func([]byte) error
}

// registry: station ID -> uska current connection (is gateway process ke andar).
// Kai gateways chalane par har gateway ka apna registry hota hai; commands DB ke
// raaste jaate hain, isliye har gateway sirf apne stations ke commands uthata hai.
type registry struct {
	mu sync.Mutex
	m  map[uuid.UUID]entry
}

func newRegistry() *registry { return &registry{m: make(map[uuid.UUID]entry)} }

// Register naya connection darj karta hai; purana (agar tha) band kar deta hai.
func (r *registry) Register(id uuid.UUID, gen int64, closeFn func(), send func([]byte) error) (replaced bool) {
	r.mu.Lock()
	old, ok := r.m[id]
	r.m[id] = entry{gen: gen, closeFn: closeFn, send: send}
	r.mu.Unlock()
	if ok {
		old.closeFn()
	}
	return ok
}

// Unregister sirf tab hatata hai jab entry ab bhi isi generation ki ho.
func (r *registry) Unregister(id uuid.UUID, gen int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e, ok := r.m[id]; ok && e.gen == gen {
		delete(r.m, id)
	}
}

// Send station ke current connection par message likhta hai.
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