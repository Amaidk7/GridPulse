package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"math/rand"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/Amaidk7/gridpulse/internal/observability"
	"github.com/Amaidk7/gridpulse/internal/ocpp/actions"
	"github.com/Amaidk7/gridpulse/internal/ocpp/frame"
)

func main() {
	url := flag.String("url", "ws://localhost:9000/ocpp", "gateway base URL")
	prefix := flag.String("prefix", "CP-DEL-", "station ID prefix")
	count := flag.Int("count", 1, "number of simulated stations")
	password := flag.String("password", "secret123", "station password")
	hb := flag.Duration("heartbeat", 0, "override heartbeat interval, e.g. 5s (0 = use server value)")
	flag.Parse()

	log := observability.NewLogger("info", "simulator")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var wg sync.WaitGroup
	for i := 1; i <= *count; i++ {
		id := fmt.Sprintf("%s%03d", *prefix, i)
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			// small random delay so 10 stations do not connect at the same instant
			select {
			case <-time.After(time.Duration(rand.Intn(2000)) * time.Millisecond):
			case <-ctx.Done():
				return
			}
			runStation(ctx, *url, id, *password, *hb, log.With("station", id))
		}(id)
	}
	wg.Wait()
}

// runStation keeps reconnecting until the program is stopped.
func runStation(ctx context.Context, base, id, pass string, hbOverride time.Duration, log *slog.Logger) {
	for ctx.Err() == nil {
		if err := session(ctx, base, id, pass, hbOverride, log); err != nil {
			log.Warn("session ended", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(3*time.Second + time.Duration(rand.Intn(1000))*time.Millisecond):
		}
	}
}

func session(ctx context.Context, base, id, pass string, hbOverride time.Duration, log *slog.Logger) error {
	dialer := websocket.Dialer{
		Subprotocols:     []string{"ocpp1.6"},
		HandshakeTimeout: 10 * time.Second,
	}
	header := http.Header{}
	header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(id+":"+pass)))

	conn, resp, err := dialer.DialContext(ctx, base+"/"+id, header)
	if err != nil {
		if resp != nil {
			return fmt.Errorf("dial failed (HTTP %d): %w", resp.StatusCode, err)
		}
		return fmt.Errorf("dial failed: %w", err)
	}
	defer conn.Close()

	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()

	// call sends one CALL and waits for its reply (simple request/response).
	call := func(action string, payload any) (*frame.Frame, error) {
		msgID := uuid.NewString()
		msg, err := frame.NewCall(msgID, action, payload)
		if err != nil {
			return nil, err
		}
		_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if err := conn.WriteMessage(websocket.TextMessage, msg); err != nil {
			return nil, err
		}
		_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
		_, data, err := conn.ReadMessage()
		if err != nil {
			return nil, err
		}
		f, err := frame.Parse(data)
		if err != nil {
			return nil, err
		}
		if f.ID != msgID {
			return nil, fmt.Errorf("reply id %q does not match request %q", f.ID, msgID)
		}
		if f.Type == frame.CallError {
			return nil, fmt.Errorf("server error %s: %s", f.ErrorCode, f.ErrorDescription)
		}
		return f, nil
	}

	// 1) BootNotification
	f, err := call("BootNotification", map[string]string{
		"chargePointVendor": "GridPulse Simulator",
		"chargePointModel":  "GP-AC-22",
		"firmwareVersion":   "0.1.0",
	})
	if err != nil {
		return fmt.Errorf("boot: %w", err)
	}
	var boot actions.BootNotificationResp
	if err := json.Unmarshal(f.Payload, &boot); err != nil {
		return fmt.Errorf("boot response: %w", err)
	}
	if boot.Status != "Accepted" {
		return fmt.Errorf("boot not accepted: %s", boot.Status)
	}
	interval := time.Duration(boot.Interval) * time.Second
	if hbOverride > 0 {
		interval = hbOverride
	}
	log.Info("booted", "heartbeat_interval", interval.String())

	// 2) Heartbeat forever
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if _, err := call("Heartbeat", struct{}{}); err != nil {
				return fmt.Errorf("heartbeat: %w", err)
			}
			log.Info("heartbeat ok")
		}
	}
}
