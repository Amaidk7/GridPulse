
package live

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/Amaidk7/gridpulse/internal/metrics"
)

type Message struct {
	Event  string
	Tenant string // sirf isi tenant ke clients ko jayega
	Data   []byte
}

// Har client ka buffer chhota aur bounded hai: memory kabhi bekaar nahi badhti.
const clientBuffer = 64

type client struct {
	ch     chan Message
	tenant string
}

type Hub struct {
	mu      sync.Mutex
	clients map[*client]struct{}
	closed  bool
}

func NewHub() *Hub { return &Hub{clients: make(map[*client]struct{})} }

func (h *Hub) subscribe(tenant string) *client {
	c := &client{ch: make(chan Message, clientBuffer), tenant: tenant}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		close(c.ch)
		return c
	}
	h.clients[c] = struct{}{}
	metrics.LiveClients.Set(float64(len(h.clients)))
	return c
}

func (h *Hub) unsubscribe(c *client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.clients[c]; ok {
		delete(h.clients, c)
		close(c.ch)
		metrics.LiveClients.Set(float64(len(h.clients)))
	}
}

// Publish sirf message ke tenant ke clients ko deta hai. Dheema client (buffer bhar gaya)
// disconnect ho jata hai; browser reconnect karke sab dobara fetch karta hai.
// Tenant khali ho to kisi ko nahi jata (fail closed).
func (h *Hub) Publish(m Message) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		if c.tenant != m.Tenant {
			continue
		}
		select {
		case c.ch <- m:
		default:
			delete(h.clients, c)
			close(c.ch)
			metrics.LiveClientsDropped.Inc()
			metrics.LiveClients.Set(float64(len(h.clients)))
		}
	}
}

func (h *Hub) ClientCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.clients)
}

func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for c := range h.clients {
		close(c.ch)
		delete(h.clients, c)
	}
	metrics.LiveClients.Set(0)
}

func serverTime() []byte {
	b, _ := json.Marshal(map[string]string{"server_time": time.Now().UTC().Format(time.RFC3339)})
	return b
}

func writeEvent(w http.ResponseWriter, event string, data []byte) error {
	_, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
	return err
}

// Serve ek authenticated client ko stream karta hai. stillValid har ping par chalta hai:
// session revoke/expire ya user disable hua to stream band ho jati hai.
func (h *Hub) Serve(w http.ResponseWriter, r *http.Request, tenant string, stillValid func(context.Context) bool) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	hd := w.Header()
	hd.Set("Content-Type", "text/event-stream")
	hd.Set("Cache-Control", "no-cache")
	hd.Set("Connection", "keep-alive")
	hd.Set("X-Accel-Buffering", "no")

	c := h.subscribe(tenant)
	defer h.unsubscribe(c)

	_, _ = fmt.Fprint(w, "retry: 3000\n\n")
	if err := writeEvent(w, "hello", serverTime()); err != nil {
		return
	}
	flusher.Flush()

	ping := time.NewTicker(10 * time.Second)
	defer ping.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ping.C:
			if stillValid != nil && !stillValid(r.Context()) {
				return
			}
			if err := writeEvent(w, "ping", serverTime()); err != nil {
				return
			}
			flusher.Flush()
		case m, open := <-c.ch:
			if !open {
				return
			}
			if err := writeEvent(w, m.Event, m.Data); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
