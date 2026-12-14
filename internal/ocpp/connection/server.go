
package connection

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/Amaidk7/gridpulse/internal/commands"
	"github.com/Amaidk7/gridpulse/internal/metrics"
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

var upgrader = websocket.Upgrader{
	Subprotocols: []string{subprotocol},
	CheckOrigin:  func(r *http.Request) bool { return true },
}

type Server struct {
	Ctx      context.Context
	Stations *station.Repo
	Commands *commands.Repo
	Handler  *handlers.Handler
	Log      *slog.Logger

	regOnce sync.Once
	reg     *registry
}

func (s *Server) registry() *registry {
	s.regOnce.Do(func() { s.reg = newRegistry() })
	return s.reg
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

	user, pass, ok := r.BasicAuth()
	if !ok || user != id {
		w.Header().Set("WWW-Authenticate", `Basic realm="ocpp"`)
		metrics.OCPPAuthFailures.Inc()
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	st, err := s.Stations.Authenticate(r.Context(), id, pass)
	if err != nil {
		if errors.Is(err, station.ErrUnauthorized) {
			w.Header().Set("WWW-Authenticate", `Basic realm="ocpp"`)
			metrics.OCPPAuthFailures.Inc()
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
		return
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

	// gorilla/websocket mein ek time par ek hi writer. Responses, pings aur commands
	// teeno isi write() se jaate hain.
	var wmu sync.Mutex
	write := func(msgType int, data []byte) error {
		wmu.Lock()
		defer wmu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(writeWait))
		return conn.WriteMessage(msgType, data)
	}

	gen, err := s.Stations.BeginConnection(ctx, st.ID)
	if err != nil {
		log.Error("begin connection failed", "err", err)
		_ = conn.Close()
		return
	}
	log = log.With("generation", gen)

	replaced := s.registry().Register(st.ID, gen,
		func() { _ = conn.Close() },
		func(b []byte) error { return write(websocket.TextMessage, b) })
	if replaced {
		log.Warn("closed an older connection of the same station")
	}
	defer s.registry().Unregister(st.ID, gen)
	metrics.OCPPConnectionsActive.Inc()
	metrics.OCPPConnectionsTotal.Inc()

	conn.SetReadLimit(maxMessageSize)
	_ = conn.SetReadDeadline(time.Now().Add(pongWait))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(pongWait))
	})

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

	endReason := "closed"
	defer func() {
		_ = conn.Close()
		metrics.OCPPConnectionsActive.Dec()
		endCtx, c := context.WithTimeout(context.Background(), 5*time.Second)
		defer c()
		superseded, err := s.Stations.EndConnection(endCtx, st.ID, gen, endReason)
		if err != nil {
			log.Error("end connection failed", "err", err)
			return
		}
		kind := "closed"
		if superseded {
			kind = "superseded"
		}
		metrics.OCPPDisconnects.WithLabelValues(kind).Inc()
		log.Info("station disconnected", "superseded", superseded, "reason", endReason)
	}()

	log.Info("station connected")
	limiter := newBucket(messageRate, messageBurst)
	badFrames := newStrikes(invalidFrameWindow, invalidFrameLimit)

	for {
		msgType, data, err := conn.ReadMessage()
		if err != nil {
			endReason = err.Error()
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(pongWait))
		
				if msgType != websocket.TextMessage {
			s.closeForPolicy(log, conn, &endReason, websocket.CloseUnsupportedData, "binary_frame", "OCPP-J frames must be text")
			return
		}
		if !limiter.allow(time.Now()) {
			s.closeForPolicy(log, conn, &endReason, websocket.ClosePolicyViolation, "rate_limit", "too many messages")
			return
		}

		f, err := frame.Parse(data)
		if err != nil {
			metrics.OCPPInvalidFrames.Inc()
			if badFrames.add(time.Now()) {
				s.closeForPolicy(log, conn, &endReason, websocket.ClosePolicyViolation, "invalid_frames", "too many invalid frames")
				return
			}
			log.Warn("bad frame", "err", err)
			if werr := write(websocket.TextMessage, frame.NewCallError("-1", "FormationViolation", err.Error())); werr != nil {
				endReason = werr.Error()
				return
			}
			continue
		}

		switch f.Type {
		case frame.Call:
			resp := s.instrumentedCall(ctx, st, f)
			if err := write(websocket.TextMessage, resp); err != nil {
				endReason = err.Error()
				return
			}
		case frame.CallResult, frame.CallError:
			// Station hamare bheje hue command ka jawab de raha hai
			s.handleCommandResponse(ctx, log, st, f)
		}
	}
}

func (s *Server) handleCommandResponse(ctx context.Context, log *slog.Logger, st *station.Station, f *frame.Frame) {
	resp := commands.Response{MessageID: f.ID}
	if f.Type == frame.CallError {
		resp.IsError = true
		resp.ErrorCode = f.ErrorCode
		resp.ErrorDescription = f.ErrorDescription
	} else {
		resp.Payload = f.Payload
	}
	handled, err := s.Commands.HandleResponse(ctx, st.TenantID, st.ID, resp)
	switch {
	case err != nil:
		log.Error("handle command response failed", "message_id", f.ID, "err", err)
	case !handled:
		log.Warn("reply for an unknown or already finished command", "message_id", f.ID)
	default:
		log.Info("command reply recorded", "message_id", f.ID)
	}
}
