package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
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

// activeSession: abhi chal raha session. txID 0 hai jab tak server transactionId na de.
type activeSession struct {
	connector int
	txID      int
	stop      chan string // remote stop ka reason yahan aata hai
	limited bool  // SetChargingProfile se limit mili?
	limitW  int64 // watts
}

type sim struct {
	id      string
	opts    options
	log     *slog.Logger
	rng     *rand.Rand
	meterWh int     // cumulative energy register
	open    *openTx // connection tootne par atka transaction

	linkMu   sync.Mutex
	linkCall callFn
	linkConn *websocket.Conn

	activeMu sync.Mutex
	active   *activeSession
}

// ---------- Connection (ek reader goroutine, request/response ID se match) ----------

type link struct {
	conn    *websocket.Conn
	wmu     sync.Mutex
	pmu     sync.Mutex
	pending map[string]chan *frame.Frame
	closed  chan struct{}
}

func newLink(conn *websocket.Conn) *link {
	return &link{
		conn:    conn,
		pending: make(map[string]chan *frame.Frame),
		closed:  make(chan struct{}),
	}
}

func (l *link) write(data []byte) error {
	l.wmu.Lock()
	defer l.wmu.Unlock()
	_ = l.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return l.conn.WriteMessage(websocket.TextMessage, data)
}

// call request bhejta hai aur reader goroutine se uska jawab (message ID se) milne tak rukta hai.
func (l *link) call(action string, payload any) (*frame.Frame, error) {
	id := uuid.NewString()
	msg, err := frame.NewCall(id, action, payload)
	if err != nil {
		return nil, err
	}
	ch := make(chan *frame.Frame, 1)
	l.pmu.Lock()
	l.pending[id] = ch
	l.pmu.Unlock()
	defer func() {
		l.pmu.Lock()
		delete(l.pending, id)
		l.pmu.Unlock()
	}()

	if err := l.write(msg); err != nil {
		return nil, err
	}
	select {
	case f := <-ch:
		if f.Type == frame.CallError {
			return nil, fmt.Errorf("server error %s: %s (%s)", f.ErrorCode, f.ErrorDescription, action)
		}
		return f, nil
	case <-time.After(15 * time.Second):
		return nil, fmt.Errorf("timed out waiting for %s response", action)
	case <-l.closed:
		return nil, errors.New("connection closed")
	}
}

// readLoop sab incoming frames padhta hai: jawab pending call ko, aur server ke CALLs handleCall ko.
func (l *link) readLoop(handleCall func(f *frame.Frame)) error {
	for {
		_, data, err := l.conn.ReadMessage()
		if err != nil {
			return err
		}
		f, err := frame.Parse(data)
		if err != nil {
			continue
		}
		switch f.Type {
		case frame.CallResult, frame.CallError:
			l.pmu.Lock()
			ch, ok := l.pending[f.ID]
			l.pmu.Unlock()
			if ok {
				select {
				case ch <- f:
				default:
				}
			}
		case frame.Call:
			go handleCall(f) // alag goroutine: reader rukna nahi chahiye
		}
	}
}

// ---------- main ----------

func main() {
	var o options
	count := flag.Int("count", 1, "number of simulated stations")
	first := flag.Int("first", 1, "first station number (stations first .. first+count-1)")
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
	for i := *first; i < *first+*count; i++ {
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

	l := newLink(conn)
	s.setLink(l.call, conn)
	defer s.clearLink()

	sctx, cancel := context.WithCancel(ctx)
	defer cancel()

	readDone := make(chan error, 1)
	go func() {
		err := l.readLoop(func(f *frame.Frame) { s.handleServerCall(sctx, l, f) })
		close(l.closed)
		readDone <- err
	}()
	go func() { // ctx khatam ho to socket band karo taaki reads chhoot jayein
		<-sctx.Done()
		_ = conn.Close()
	}()

	f, err := l.call("BootNotification", actions.BootNotificationReq{
		ChargePointVendor: "GridPulse Simulator", ChargePointModel: "GP-AC-22", FirmwareVersion: "0.3.0",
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

	errCh := make(chan error, 3)
	go func() { errCh <- s.heartbeatLoop(sctx, l.call, interval) }()
	go func() { errCh <- s.scenarioLoop(sctx, l.call) }()
	go func() { errCh <- fmt.Errorf("connection closed: %w", <-readDone) }()

	err = <-errCh
	if ctx.Err() != nil {
		return nil
	}
	return err
}

// ---------- Server ke commands ----------

func (s *sim) handleServerCall(ctx context.Context, l *link, f *frame.Frame) {
	reply := func(status string) {
		b, err := frame.NewCallResult(f.ID, map[string]string{"status": status})
		if err == nil {
			_ = l.write(b)
		}
	}
	switch f.Action {
	case "SetChargingProfile":
		s.handleSetChargingProfile(l, f)
	case "RemoteStopTransaction":
		var req struct {
			TransactionID int `json:"transactionId"`
		}
		if err := json.Unmarshal(f.Payload, &req); err != nil {
			_ = l.write(frame.NewCallError(f.ID, "FormationViolation", "bad payload"))
			return
		}
		if s.requestStop(req.TransactionID, "Remote") {
			s.log.Info("remote stop accepted", "transaction_id", req.TransactionID)
			reply("Accepted") // pehle jawab, phir asli stop (session goroutine karegi)
		} else {
			s.log.Warn("remote stop rejected: no such active transaction here", "transaction_id", req.TransactionID)
			reply("Rejected")
		}

	case "RemoteStartTransaction":
		var req struct {
			ConnectorID *int   `json:"connectorId"`
			IDTag       string `json:"idTag"`
		}
		if err := json.Unmarshal(f.Payload, &req); err != nil || req.IDTag == "" {
			_ = l.write(frame.NewCallError(f.ID, "FormationViolation", "bad payload"))
			return
		}
		connector := 1
		if req.ConnectorID != nil {
			connector = *req.ConnectorID
		}
		if s.startRemote(ctx, l, connector, req.IDTag) {
			s.log.Info("remote start accepted", "connector", connector)
			reply("Accepted")
		} else {
			s.log.Warn("remote start rejected: busy or invalid connector", "connector", connector)
			reply("Rejected")
		}

	default:
		_ = l.write(frame.NewCallError(f.ID, "NotImplemented", "action not supported: "+f.Action))
	}
}

// ---------- Active session ka hisaab ----------

func (s *sim) tryBegin(connector int) (*activeSession, bool) {
	s.activeMu.Lock()
	defer s.activeMu.Unlock()
	if s.active != nil {
		return nil, false
	}
	act := &activeSession{connector: connector, stop: make(chan string, 1)}
	s.active = act
	return act, true
}

func (s *sim) endSession(act *activeSession) {
	s.activeMu.Lock()
	defer s.activeMu.Unlock()
	if s.active == act {
		s.active = nil
	}
}

// requestStop true deta hai agar ye transaction abhi is station par sach mein chal raha hai.
func (s *sim) requestStop(txID int, reason string) bool {
	s.activeMu.Lock()
	defer s.activeMu.Unlock()
	if s.active == nil || s.active.txID == 0 || s.active.txID != txID {
		return false
	}
	select {
	case s.active.stop <- reason:
	default:
	}
	return true
}

func (s *sim) startRemote(ctx context.Context, l *link, connector int, idTag string) bool {
	if connector < 1 || connector > 2 || idTag == "" {
		return false
	}
	act, ok := s.tryBegin(connector)
	if !ok {
		return false
	}
	go func() {
		defer s.endSession(act)
		// RemoteStart mein Authorize alag se nahi hota; seedha StartTransaction
		if err := s.chargeSession(ctx, l.call, connector, idTag, act, false); err != nil && ctx.Err() == nil {
			s.log.Warn("remote-started session failed", "err", err)
		}
	}()
	return true
}

// ---------- Loops ----------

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
		if err := s.sendStop(call, s.opts.idTag, s.open.id, "PowerLoss"); err != nil {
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

	wait := time.Duration(s.rng.Int63n(int64(s.opts.sessionEvery)))
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
		wait = s.opts.sessionEvery

		act, ok := s.tryBegin(1)
		if !ok {
			continue // koi aur session (jaise remote-start wala) chal raha hai
		}
		err := s.chargeSession(ctx, call, 1, s.opts.idTag, act, true)
		s.endSession(act)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("charge session: %w", err)
		}
	}
}

func (s *sim) chargeSession(ctx context.Context, call callFn, connector int, idTag string,
	act *activeSession, authorize bool) error {

	if authorize {
		f, err := call("Authorize", actions.AuthorizeReq{IDTag: idTag})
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
	}
	if err := s.status(call, connector, "Preparing", "NoError"); err != nil {
		return err
	}

	startReq := actions.StartTransactionReq{
		ConnectorID: connector, IDTag: idTag, MeterStart: s.meterWh, Timestamp: nowStr(),
	}
	f, err := call("StartTransaction", startReq)
	if err != nil {
		return fmt.Errorf("start: %w", err)
	}
	var start actions.StartTransactionResp
	if err := json.Unmarshal(f.Payload, &start); err != nil {
		return err
	}
	if start.IDTagInfo.Status != "Accepted" {
		s.log.Warn("start refused by server, session not started", "status", start.IDTagInfo.Status)
		return s.status(call, connector, "Available", "NoError")
	}
	txID := start.TransactionID
	s.activeMu.Lock()
	act.txID = txID // ab RemoteStop is transaction ko pehchaan sakta hai
	s.activeMu.Unlock()
	s.open = &openTx{id: txID}
	s.log.Info("session started", "transaction_id", txID, "connector", connector, "meter_start", startReq.MeterStart)

	if s.opts.duplicate {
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

	ticker := time.NewTicker(s.opts.meterInterval)
	defer ticker.Stop()
	deadline := time.NewTimer(s.opts.chargeTime)
	defer deadline.Stop()

	stopReason := "Local"
	suspended := false
	for charging := true; charging; {
		select {
		case <-ctx.Done():
			return nil
		case <-deadline.C:
			charging = false
		case reason := <-act.stop: // server ne RemoteStopTransaction bheja
			stopReason = reason
			charging = false
		case <-ticker.C:
			powerW := s.currentPowerW(act)
			if err := s.syncSuspendState(call, connector, powerW, &suspended); err != nil {
				return err
			}
			s.meterWh += int(float64(powerW) * s.opts.meterInterval.Hours() * s.opts.speedup)
			mv := s.meterValuesAt(connector, txID, powerW)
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

	if err := s.status(call, connector, "Finishing", "NoError"); err != nil {
		return err
	}
	if err := s.sendStop(call, idTag, txID, stopReason); err != nil {
		return err
	}
	s.open = nil
	s.log.Info("session finished", "transaction_id", txID, "reason", stopReason, "energy_wh", s.meterWh-startReq.MeterStart)
	return s.status(call, connector, "Available", "NoError")
}

func (s *sim) sendStop(call callFn, idTag string, txID int, reason string) error {
	stop := actions.StopTransactionReq{
		IDTag: idTag, MeterStop: s.meterWh, Timestamp: nowStr(), TransactionID: txID, Reason: reason,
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