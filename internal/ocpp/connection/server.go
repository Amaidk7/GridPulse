package connection

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/Amaidk7/gridpulse/internal/ocpp/frame"
	"github.com/Amaidk7/gridpulse/internal/ocpp/handlers"
	"github.com/Amaidk7/gridpulse/internal/station"
)

const (
	subprotocol    = "ocpp1.6"
	pongWait       = 90 * time.Second
	pingPeriod     = 30 * time.Second
	writeWait      = 10 * time.Second
	maxMessageSize = 64 * 1024
)

// CheckOrigin returns true because chargers are not browsers. Authentication
// (Basic auth with a per-station password) is what protects this endpoint.
var upgrader = websocket.Upgrader{
	Subprotocols: []string{subprotocol},
	CheckOrigin:  func(r *http.Request) bool { return true },
}

type Server struct {
	Ctx      context.Context // cancelled on shutdown; closes all connections
	Stations *station.Repo
	Handler  *handlers.Handler
	Log      *slog.Logger
}

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /ocpp/{id}", s.serveWS)
	return mux
}

func (s *Server) serveWS(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	// Never trust the ID in the URL alone: check the password.
	user, pass, ok := r.BasicAuth()
	if !ok || user != id {
		w.Header().Set("WWW-Authenticate", `Basic realm="ocpp"`)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	st, err := s.Stations.Authenticate(r.Context(), id, pass)
	if err != nil {
		if errors.Is(err, station.ErrUnauthorized) {
			w.Header().Set("WWW-Authenticate", `Basic realm="ocpp"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		s.Log.Error("auth lookup failed", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	if !hasSubprotocol(r) {
		http.Error(w, "subprotocol ocpp1.6 required", http.StatusBadRequest)
		return
	}

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return // Upgrade already replied with an error
	}
	s.run(st, conn)
}

func hasSubprotocol(r *http.Request) bool {
	for _, p := range websocket.Subprotocols(r) {
		if p == subprotocol {
			return true
		}
	}
	return false
}

func (s *Server) run(st *station.Station, conn *websocket.Conn) {
	log := s.Log.With("station", st.Code)
	ctx, cancel := context.WithCancel(s.Ctx)
	defer cancel()

	// gorilla/websocket allows only ONE writer at a time, so we lock.
	var wmu sync.Mutex
	write := func(msgType int, data []byte) error {
		wmu.Lock()
		defer wmu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(writeWait))
		return conn.WriteMessage(msgType, data)
	}

	conn.SetReadLimit(maxMessageSize)
	_ = conn.SetReadDeadline(time.Now().Add(pongWait))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(pongWait))
	})

	// Keep-alive pings; also closes the socket when the server shuts down.
	go func() {
		t := time.NewTicker(pingPeriod)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				_ = conn.Close()
				return
			case <-t.C:
				if err := write(websocket.PingMessage, nil); err != nil {
					_ = conn.Close()
					return
				}
			}
		}
	}()

	defer func() {
		_ = conn.Close()
		offCtx, c := context.WithTimeout(context.Background(), 5*time.Second)
		defer c()
		if err := s.Stations.SetOffline(offCtx, st.ID); err != nil {
			log.Error("set offline failed", "err", err)
		}
		log.Info("station disconnected")
	}()

	log.Info("station connected")

	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			log.Info("read ended", "reason", err.Error())
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(pongWait))

		f, err := frame.Parse(data)
		if err != nil {
			log.Warn("bad frame", "err", err)
			if werr := write(websocket.TextMessage, frame.NewCallError("-1", "FormationViolation", err.Error())); werr != nil {
				return
			}
			continue
		}

		switch f.Type {
		case frame.Call:
			resp := s.Handler.HandleCall(ctx, st, f)
			if err := write(websocket.TextMessage, resp); err != nil {
				return
			}
		default:
			// CALLRESULT/CALLERROR answer commands we send to stations.
			// We have no such commands until M5.
			log.Debug("ignoring response frame", "id", f.ID)
		}
	}
}
