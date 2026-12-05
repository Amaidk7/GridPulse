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
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/Amaidk7/gridpulse/internal/observability"
	"github.com/Amaidk7/gridpulse/internal/ocpp/actions"
	"github.com/Amaidk7/gridpulse/internal/ocpp/frame"
)

type options struct {
	baseURL       string
	password      string
	idTag         string
	heartbeat     time.Duration
	sessionEvery  time.Duration
	chargeTime    time.Duration
	meterInterval time.Duration
	powerKW       float64
	speedup       float64
	duplicate     bool
	seed          int64
}

type callFn func(action string, payload any) (*frame.Frame, error)

type openTx struct{ id int }

type sim struct {
	id      string
	opts    options
	log     *slog.Logger
	rng     *rand.Rand
	meterWh int     // cumulative energy register (kabhi kam nahi hota)
	open    *openTx // abhi chal raha transaction (agar connection toot jaye)
	linkMu   sync.Mutex
	linkCall callFn
	linkConn *websocket.Conn
}

func main() {
	var o options
	count := flag.Int("count", 1, "number of simulated stations")
	prefix := flag.String("prefix", "CP-DEL-", "station ID prefix")
	logLevel := flag.String("log-level", "info", "debug|info|warn|error")
	control := flag.String("control", "", "control HTTP address, e.g. 127.0.0.1:9100 (empty = off)")
	flag.StringVar(&o.baseURL, "url", "ws://localhost:9000/ocpp", "gateway base URL")
	flag.StringVar(&o.password, "password", "secret123", "station password")
	flag.StringVar(&o.idTag, "tag", "TAG-DRIVER-1", "RFID tag used for charging")
	flag.DurationVar(&o.heartbeat, "heartbeat", 0, "override heartbeat interval, e.g. 5s (0 = server value)")
	flag.DurationVar(&o.sessionEvery, "session-every", 20*time.Second, "gap between charging sessions (0 = never charge)")
	flag.DurationVar(&o.chargeTime, "charge-time", 12*time.Second, "how long one session lasts (real time)")
	flag.DurationVar(&o.meterInterval, "meter-interval", 3*time.Second, "MeterValues interval (real time)")
	flag.Float64Var(&o.powerKW, "power-kw", 22, "charging power in kW")
	flag.Float64Var(&o.speedup, "speedup", 60, "simulated minutes per real second")
	flag.BoolVar(&o.duplicate, "duplicate", false, "send Start/Meter/Stop messages twice to test duplicate handling")
	flag.Int64Var(&o.seed, "seed", 1, "random seed (same seed = same behaviour)")
	flag.Parse()

	log := observability.NewLogger(*logLevel, "simulator")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	sims := make(map[string]*sim)
	var wg sync.WaitGroup
	for i := 1; i <= *count; i++ {
		id := fmt.Sprintf("%s%03d", *prefix, i)
		s := &sim{id: id, opts: o, log: log.With("station", id), rng: rand.New(rand.NewSource(o.seed + int64(i)))}
		sims[id] = s
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case <-time.After(time.Duration(rand.Intn(2000)) * time.Millisecond):
			case <-ctx.Done():
				return
			}
			s.run(ctx)
		}()
	}
	if *control != "" {
		go serveControl(ctx, *control, sims, log)
	}
	wg.Wait()
}

func nowStr() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000Z") }

// run: connection tootne par dobara connect karta rehta hai.
func (s *sim) run(ctx context.Context) {
	for ctx.Err() == nil {
		if err := s.session(ctx); err != nil {
			s.log.Warn("session ended", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(3*time.Second + time.Duration(rand.Intn(1000))*time.Millisecond):
		}
	}
}

func (s *sim) session(ctx context.Context) error {
	dialer := websocket.Dialer{Subprotocols: []string{"ocpp1.6"}, HandshakeTimeout: 10 * time.Second}
	header := http.Header{}
	header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(s.id+":"+s.opts.password)))

	conn, resp, err := dialer.DialContext(ctx, s.opts.baseURL+"/"+s.id, header)
	if err != nil {
		if resp != nil {
			return fmt.Errorf("dial failed (HTTP %d): %w", resp.StatusCode, err)
		}
		return fmt.Errorf("dial failed: %w", err)
	}
	defer conn.Close()

	// Do goroutines (heartbeat + charging) ek hi connection use karte hain,
	// isliye call() ko mutex se lock karte hain: ek time pe ek hi request/response.
	var mu sync.Mutex
	call := func(action string, payload any) (*frame.Frame, error) {
		mu.Lock()
		defer mu.Unlock()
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
			return nil, fmt.Errorf("server error %s: %s (%s)", f.ErrorCode, f.ErrorDescription, action)
		}
		return f, nil
	}


	s.setLink(call, conn)
	defer s.clearLink()

	f, err := call("BootNotification", actions.BootNotificationReq{
		ChargePointVendor: "GridPulse Simulator", ChargePointModel: "GP-AC-22", FirmwareVersion: "0.2.0",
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
	if s.opts.heartbeat > 0 {
		interval = s.opts.heartbeat
	}
	s.log.Info("booted", "heartbeat_interval", interval.String())

	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { // ctx khatam ho to socket band karo taaki atke hue reads chhoot jayein
		<-sctx.Done()
		_ = conn.Close()
	}()

	errCh := make(chan error, 2)
	go func() { errCh <- s.heartbeatLoop(sctx, call, interval) }()
	go func() { errCh <- s.scenarioLoop(sctx, call) }()

	err = <-errCh
	if ctx.Err() != nil {
		return nil
	}
	return err
}

func (s *sim) heartbeatLoop(ctx context.Context, call callFn, interval time.Duration) error {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			if _, err := call("Heartbeat", struct{}{}); err != nil {
				return fmt.Errorf("heartbeat: %w", err)
			}
			s.log.Debug("heartbeat ok")
		}
	}
}

func (s *sim) status(call callFn, connector int, status, errCode string) error {
	_, err := call("StatusNotification", actions.StatusNotificationReq{
		ConnectorID: connector, ErrorCode: errCode, Status: status, Timestamp: nowStr(),
	})
	if err != nil {
		return fmt.Errorf("status %s: %w", status, err)
	}
	return nil
}

func (s *sim) scenarioLoop(ctx context.Context, call callFn) error {
	// Reconnect ke baad: pehle atka hua purana transaction band karo
	if s.open != nil {
		s.log.Info("closing transaction left open before disconnect", "transaction_id", s.open.id)
		if err := s.sendStop(call, s.open.id, "PowerLoss"); err != nil {
			return err
		}
		s.open = nil
	}
	for c := 1; c <= 2; c++ {
		if err := s.status(call, c, "Available", "NoError"); err != nil {
			return err
		}
	}
	if s.opts.sessionEvery <= 0 {
		<-ctx.Done()
		return nil
	}

	wait := time.Duration(s.rng.Int63n(int64(s.opts.sessionEvery))) // stations ek saath start na hon
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
		if err := s.chargeSession(ctx, call, 1); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("charge session: %w", err)
		}
		wait = s.opts.sessionEvery
	}
}

func (s *sim) chargeSession(ctx context.Context, call callFn, connector int) error {
	// 1) Authorize
	f, err := call("Authorize", actions.AuthorizeReq{IDTag: s.opts.idTag})
	if err != nil {
		return fmt.Errorf("authorize: %w", err)
	}
	var auth actions.AuthorizeResp
	if err := json.Unmarshal(f.Payload, &auth); err != nil {
		return err
	}
	if auth.IDTagInfo.Status != "Accepted" {
		s.log.Warn("authorize refused, not charging", "status", auth.IDTagInfo.Status)
		return nil
	}
	if err := s.status(call, connector, "Preparing", "NoError"); err != nil {
		return err
	}

	// 2) StartTransaction
	startReq := actions.StartTransactionReq{
		ConnectorID: connector, IDTag: s.opts.idTag, MeterStart: s.meterWh, Timestamp: nowStr(),
	}
	f, err = call("StartTransaction", startReq)
	if err != nil {
		return fmt.Errorf("start: %w", err)
	}
	var start actions.StartTransactionResp
	if err := json.Unmarshal(f.Payload, &start); err != nil {
		return err
	}
	if start.IDTagInfo.Status != "Accepted" {
		s.log.Warn("start refused", "status", start.IDTagInfo.Status)
		return s.status(call, connector, "Available", "NoError")
	}
	txID := start.TransactionID
	s.open = &openTx{id: txID}
	s.log.Info("session started", "transaction_id", txID, "meter_start", startReq.MeterStart)

	if s.opts.duplicate { // bilkul same message dobara bhejo
		f2, err := call("StartTransaction", startReq)
		if err != nil {
			return fmt.Errorf("duplicate start: %w", err)
		}
		var start2 actions.StartTransactionResp
		_ = json.Unmarshal(f2.Payload, &start2)
		s.log.Info("duplicate StartTransaction sent", "same_transaction_id", start2.TransactionID == txID)
	}

	if err := s.status(call, connector, "Charging", "NoError"); err != nil {
		return err
	}

	// 3) MeterValues
	ticker := time.NewTicker(s.opts.meterInterval)
	defer ticker.Stop()
	deadline := time.NewTimer(s.opts.chargeTime)
	defer deadline.Stop()

	for charging := true; charging; {
		select {
		case <-ctx.Done():
			return nil
		case <-deadline.C:
			charging = false
		case <-ticker.C:
			// energy = power(W) * simulated hours
			s.meterWh += int(s.opts.powerKW * 1000 * s.opts.meterInterval.Hours() * s.opts.speedup)
			mv := s.meterValues(connector, txID)
			if _, err := call("MeterValues", mv); err != nil {
				return fmt.Errorf("meter values: %w", err)
			}
			if s.opts.duplicate {
				if _, err := call("MeterValues", mv); err != nil {
					return fmt.Errorf("duplicate meter values: %w", err)
				}
			}
		}
	}

	// 4) Stop
	if err := s.status(call, connector, "Finishing", "NoError"); err != nil {
		return err
	}
	if err := s.sendStop(call, txID, "Local"); err != nil {
		return err
	}
	s.open = nil
	s.log.Info("session finished", "transaction_id", txID, "energy_wh", s.meterWh-startReq.MeterStart)
	return s.status(call, connector, "Available", "NoError")
}

func (s *sim) sendStop(call callFn, txID int, reason string) error {
	stop := actions.StopTransactionReq{
		IDTag: s.opts.idTag, MeterStop: s.meterWh, Timestamp: nowStr(), TransactionID: txID, Reason: reason,
	}
	if _, err := call("StopTransaction", stop); err != nil {
		return fmt.Errorf("stop: %w", err)
	}
	if s.opts.duplicate {
		if _, err := call("StopTransaction", stop); err != nil {
			return fmt.Errorf("duplicate stop: %w", err)
		}
	}
	return nil
}

func (s *sim) meterValues(connector, txID int) actions.MeterValuesReq {
	return actions.MeterValuesReq{
		ConnectorID:   connector,
		TransactionID: &txID,
		MeterValue: []actions.MeterValue{{
			Timestamp: nowStr(),
			SampledValue: []actions.SampledValue{
				{Value: strconv.Itoa(s.meterWh), Measurand: "Energy.Active.Import.Register", Unit: "Wh"},
				{Value: strconv.Itoa(int(s.opts.powerKW * 1000)), Measurand: "Power.Active.Import", Unit: "W"},
			},
		}},
	}
}