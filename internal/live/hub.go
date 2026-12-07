package live

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

type Message struct {
	Event string // SSE event ka naam (jaise "SessionStopped")
	Data  []byte // ek line ka JSON
}

// Har client ka buffer chhota aur bounded hai: memory kabhi bekaar nahi badhti.
const clientBuffer = 64

type Hub struct {
	mu      sync.Mutex
	clients map[chan Message]struct{}
	closed  bool
}

func NewHub() *Hub { return &Hub{clients: make(map[chan Message]struct{})} }

func (h *Hub) subscribe() chan Message {
	ch := make(chan Message, clientBuffer)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		close(ch)
		return ch
	}
	h.clients[ch] = struct{}{}
	return ch
}

func (h *Hub) unsubscribe(ch chan Message) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.clients[ch]; ok {
		delete(h.clients, ch)
		close(ch)
	}
}

// Publish kabhi block nahi karta. Jis client ka buffer bhar jaye (bahut dheema) use
// disconnect kar dete hain: browser khud reconnect karta hai aur sab dobara fetch karta hai.
func (h *Hub) Publish(m Message) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.clients {
		select {
		case ch <- m:
		default:
			delete(h.clients, ch)
			close(ch)
		}
	}
}

func (h *Hub) ClientCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.clients)
}

// Close sab clients ko band kar deta hai (server shutdown par).
func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for ch := range h.clients {
		close(ch)
		delete(h.clients, ch)
	}
}

func serverTime() []byte {
	b, _ := json.Marshal(map[string]string{"server_time": time.Now().UTC().Format(time.RFC3339)})
	return b
}

func writeEvent(w http.ResponseWriter, event string, data []byte) error {
	_, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
	return err
}

// ServeHTTP: GET /stream (Server-Sent Events)
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	hd := w.Header()
	hd.Set("Content-Type", "text/event-stream")
	hd.Set("Cache-Control", "no-cache")
	hd.Set("Connection", "keep-alive")
	hd.Set("X-Accel-Buffering", "no") // nginx buffering band

	ch := h.subscribe()
	defer h.unsubscribe(ch)

	_, _ = fmt.Fprint(w, "retry: 3000\n\n") // browser 3 second baad reconnect kare
	if err := writeEvent(w, "hello", serverTime()); err != nil {
		return
	}
	flusher.Flush()

	// Har 10 second ping: browser isse jaanta hai ki stream zinda hai (stale detection)
	ping := time.NewTicker(10 * time.Second)
	defer ping.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ping.C:
			if err := writeEvent(w, "ping", serverTime()); err != nil {
				return
			}
			flusher.Flush()
		case m, open := <-ch:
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