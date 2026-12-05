package connection

import (
	"sync"

	"github.com/google/uuid"
)

type entry struct {
	gen     int64
	closeFn func()
}

// registry: station ID -> uska current connection. Naya connection aate hi purana band hota hai.
// NOTE: ye sirf EK gateway process ke andar ka hai. Kai gateways chalane par ye
// information shared (jaise Redis) honi chahiye. Wo M9 mein.
type registry struct {
	mu sync.Mutex
	m  map[uuid.UUID]entry
}

func newRegistry() *registry { return &registry{m: make(map[uuid.UUID]entry)} }

// Register naya connection darj karta hai. Agar pehle se koi connection tha to use
// band kar deta hai aur true return karta hai.
func (r *registry) Register(id uuid.UUID, gen int64, closeFn func()) (replaced bool) {
	r.mu.Lock()
	old, ok := r.m[id]
	r.m[id] = entry{gen: gen, closeFn: closeFn}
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