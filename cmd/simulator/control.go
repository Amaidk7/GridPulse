package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/gorilla/websocket"
)

func (s *sim) setLink(call callFn, conn *websocket.Conn) {
	s.linkMu.Lock()
	s.linkCall, s.linkConn = call, conn
	s.linkMu.Unlock()
}

func (s *sim) clearLink() {
	s.linkMu.Lock()
	s.linkCall, s.linkConn = nil, nil
	s.linkMu.Unlock()
}

// injectStatus: chalte hue connection par koi bhi StatusNotification bhejta hai.
func (s *sim) injectStatus(connector int, status, code string) error {
	s.linkMu.Lock()
	call := s.linkCall
	s.linkMu.Unlock()
	if call == nil {
		return fmt.Errorf("station %s is not connected right now", s.id)
	}
	return s.status(call, connector, status, code)
}

// dropConnection: connection achanak toot jaata hai (jaise network chali gayi).
func (s *sim) dropConnection() error {
	s.linkMu.Lock()
	conn := s.linkConn
	s.linkMu.Unlock()
	if conn == nil {
		return fmt.Errorf("station %s is not connected right now", s.id)
	}
	return conn.Close()
}

func serveControl(ctx context.Context, addr string, sims map[string]*sim, log *slog.Logger) {
	lookup := func(w http.ResponseWriter, r *http.Request) *sim {
		s, ok := sims[r.URL.Query().Get("station")]
		if !ok {
			http.Error(w, "unknown station", http.StatusNotFound)
			return nil
		}
		return s
	}
	connectorParam := func(w http.ResponseWriter, r *http.Request) (int, bool) {
		n, err := strconv.Atoi(r.URL.Query().Get("connector"))
		if err != nil || n < 1 {
			http.Error(w, "connector must be a number >= 1", http.StatusBadRequest)
			return 0, false
		}
		return n, true
	}

	mux := http.NewServeMux()

	// POST /fault?station=CP-DEL-001&connector=2&code=GroundFailure
	mux.HandleFunc("POST /fault", func(w http.ResponseWriter, r *http.Request) {
		s := lookup(w, r)
		if s == nil {
			return
		}
		connector, ok := connectorParam(w, r)
		if !ok {
			return
		}
		code := r.URL.Query().Get("code")
		if code == "" {
			code = "OtherError"
		}
		if err := s.injectStatus(connector, "Faulted", code); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		fmt.Fprintln(w, "fault injected")
	})

	// POST /clear?station=CP-DEL-001&connector=2
	mux.HandleFunc("POST /clear", func(w http.ResponseWriter, r *http.Request) {
		s := lookup(w, r)
		if s == nil {
			return
		}
		connector, ok := connectorParam(w, r)
		if !ok {
			return
		}
		if err := s.injectStatus(connector, "Available", "NoError"); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		fmt.Fprintln(w, "fault cleared")
	})

	// POST /disconnect?station=CP-DEL-001
	mux.HandleFunc("POST /disconnect", func(w http.ResponseWriter, r *http.Request) {
		s := lookup(w, r)
		if s == nil {
			return
		}
		if err := s.dropConnection(); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		fmt.Fprintln(w, "connection dropped")
	})

	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	log.Info("simulator control server listening", "addr", addr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("control server failed", "err", err)
	}
}
