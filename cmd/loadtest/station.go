package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

var (
	errTimeout = errors.New("timed out waiting for the reply")
	errClosed  = errors.New("connection closed")
	errSetup   = errors.New("setup problem")
)

type callError struct{ code, desc string }

func (e *callError) Error() string { return e.code + ": " + e.desc }

// fatal: transport ki galti hai (CALLERROR nahi). Station ko reconnect karna hoga.
func fatal(err error) bool {
	var ce *callError
	return err != nil && !errors.As(err, &ce)
}

// ---------- OCPP-J frames, seedhe JSON mein ----------

type reply struct {
	kind    int
	id      string
	payload json.RawMessage
	code    string
	desc    string
}

func parseFrame(data []byte) (*reply, error) {
	var parts []json.RawMessage
	if err := json.Unmarshal(data, &parts); err != nil || len(parts) < 3 {
		return nil, errors.New("bad frame")
	}
	r := &reply{}
	if err := json.Unmarshal(parts[0], &r.kind); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(parts[1], &r.id); err != nil {
		return nil, err
	}
	switch r.kind {
	case 3:
		r.payload = parts[2]
	case 4:
		_ = json.Unmarshal(parts[2], &r.code)
		if len(parts) > 3 {
			_ = json.Unmarshal(parts[3], &r.desc)
		}
	}
	return r, nil
}

type link struct {
	conn    *websocket.Conn
	wmu     sync.Mutex
	pmu     sync.Mutex
	pending map[string]chan *reply
	closed  chan struct{}
}

func newLink(c *websocket.Conn) *link {
	return &link{conn: c, pending: map[string]chan *reply{}, closed: make(chan struct{})}
}

func (l *link) write(b []byte) error {
	l.wmu.Lock()
	defer l.wmu.Unlock()
	_ = l.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return l.conn.WriteMessage(websocket.TextMessage, b)
}

func (l *link) readLoop() {
	defer close(l.closed)
	for {
		_, data, err := l.conn.ReadMessage()
		if err != nil {
			return
		}
		r, err := parseFrame(data)
		if err != nil {
			continue
		}
		switch r.kind {
		case 3, 4:
			l.pmu.Lock()
			ch, ok := l.pending[r.id]
			l.pmu.Unlock()
			if ok {
				select {
				case ch <- r:
				default:
				}
			}
		case 2: // server ne command bheji (SetChargingProfile, RemoteStop...): sab ko Accepted
			go func(id string) {
				b, _ := json.Marshal([]any{3, id, map[string]string{"status": "Accepted"}})
				_ = l.write(b)
			}(r.id)
		}
	}
}

// call: bhejo, jawab ka intezaar karo, aur round-trip time lautao.
func (l *link) call(action string, payload any, timeout time.Duration) (*reply, time.Duration, error) {
	id := uuid.NewString()
	msg, err := json.Marshal([]any{2, id, action, payload})
	if err != nil {
		return nil, 0, err
	}
	ch := make(chan *reply, 1)
	l.pmu.Lock()
	l.pending[id] = ch
	l.pmu.Unlock()
	defer func() {
		l.pmu.Lock()
		delete(l.pending, id)
		l.pmu.Unlock()
	}()

	start := time.Now()
	if err := l.write(msg); err != nil {
		return nil, 0, err
	}
	select {
	case r := <-ch:
		d := time.Since(start)
		if r.kind == 4 {
			return r, d, &callError{code: r.code, desc: r.desc}
		}
		return r, d, nil
	case <-time.After(timeout):
		return nil, timeout, errTimeout
	case <-l.closed:
		return nil, 0, errClosed
	}
}

// ---------- Ek station ----------

type station struct {
	id       string
	o        *options
	col      *collector
	rng      *rand.Rand
	meterWh  int
	openTx   int
	lastDrop time.Time
}

func nowStr() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000Z") }

func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

func (s *station) do(l *link, action string, payload any) (*reply, error) {
	started := time.Now()
	r, d, err := l.call(action, payload, 15*time.Second)
	var ce *callError
	switch {
	case err == nil:
		s.col.record(action, started, d, 0)
	case errors.As(err, &ce):
		s.col.record(action, started, d, 1)
	case errors.Is(err, errTimeout):
		s.col.record(action, started, d, 2)
	}
	return r, err
}

func (s *station) status(l *link, st string) error {
	_, err := s.do(l, "StatusNotification", map[string]any{
		"connectorId": 1, "errorCode": "NoError", "status": st, "timestamp": nowStr()})
	return err
}

func runStation(ctx context.Context, o *options, col *collector, idx int, _ time.Time) {
	s := &station{
		id:      fmt.Sprintf("%s%0*d", o.prefix, o.width, o.first+idx),
		o:       o,
		col:     col,
		rng:     rand.New(rand.NewSource(o.seed + int64(idx))),
		meterWh: 1000 * (idx % 50),
	}
	if o.stations > 1 {
		if !sleepCtx(ctx, time.Duration(int64(o.ramp)*int64(idx)/int64(o.stations))) {
			return
		}
	}
	backoff := time.Second
	for ctx.Err() == nil {
		wasUp, err := s.session(ctx)
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, errSetup) {
			col.setupFailures.Add(1)
			fmt.Printf("station %s stopped: %v\n", s.id, err)
			return
		}
		if wasUp {
			col.unexpectedDrops.Add(1)
			s.lastDrop = time.Now()
			backoff = time.Second
		} else {
			backoff = min(backoff*2, 5*time.Second)
		}
		if !sleepCtx(ctx, backoff+time.Duration(s.rng.Intn(500))*time.Millisecond) {
			return
		}
	}
}

// session ek connection ki poori zindagi. (wasUp: boot tak pahunchi ya nahi)
func (s *station) session(ctx context.Context) (bool, error) {
	dialer := websocket.Dialer{Subprotocols: []string{"ocpp1.6"}, HandshakeTimeout: 15 * time.Second}
	hdr := http.Header{}
	hdr.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(s.id+":"+s.o.password)))
	conn, resp, err := dialer.DialContext(ctx, s.o.url+"/"+s.id, hdr)
	if err != nil {
		s.col.connectFailures.Add(1)
		if resp != nil && resp.StatusCode == http.StatusUnauthorized {
			return false, fmt.Errorf("%w: HTTP 401 for %s (seed ya password check karo)", errSetup, s.id)
		}
		return false, err
	}
	defer conn.Close()
	l := newLink(conn)
	go l.readLoop()

	if _, err := s.do(l, "BootNotification", map[string]any{
		"chargePointVendor": "GridPulse", "chargePointModel": "LoadTest-1", "firmwareVersion": "1.0"}); err != nil {
		s.col.connectFailures.Add(1)
		return false, err
	}
	s.col.stationUp()
	defer s.col.stationDown()
	if !s.lastDrop.IsZero() {
		s.col.addOutage(time.Since(s.lastDrop))
		s.col.reconnects.Add(1)
		s.lastDrop = time.Time{}
	}
	// Connection tootne se pehle session khula tha: pehle use PowerLoss se band karo
	if s.openTx != 0 {
		_, err := s.do(l, "StopTransaction", map[string]any{
			"transactionId": s.openTx, "meterStop": s.meterWh, "timestamp": nowStr(), "idTag": s.o.tag, "reason": "PowerLoss"})
		if fatal(err) {
			return true, err
		}
		s.openTx = 0
		s.col.sessionsStopped.Add(1)
	}
	if err := s.status(l, "Available"); fatal(err) {
		return true, err
	}

	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var once sync.Once
	var firstErr error
	fail := func(err error) { once.Do(func() { firstErr = err; cancel() }) }

	go func() { // connection chupchap mar gaya to turant pakdo
		select {
		case <-l.closed:
			fail(errClosed)
		case <-sctx.Done():
		}
	}()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if err := s.heartbeatLoop(sctx, l); err != nil {
			fail(err)
		}
	}()
	go func() {
		defer wg.Done()
		if err := s.sessionLoop(sctx, l); err != nil {
			fail(err)
		}
	}()
	wg.Wait()
	return true, firstErr
}

func (s *station) heartbeatLoop(ctx context.Context, l *link) error {
	if !sleepCtx(ctx, time.Duration(s.rng.Int63n(int64(s.o.heartbeat)))) { // sab ek saath na bhejein
		return nil
	}
	t := time.NewTicker(s.o.heartbeat)
	defer t.Stop()
	for {
		if _, err := s.do(l, "Heartbeat", struct{}{}); fatal(err) {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

type idTagInfoResp struct {
	IDTagInfo struct {
		Status string `json:"status"`
	} `json:"idTagInfo"`
}

func (s *station) sessionLoop(ctx context.Context, l *link) error {
	if s.o.noSessions {
		<-ctx.Done()
		return nil
	}
	if !sleepCtx(ctx, time.Duration(s.rng.Int63n(int64(s.o.sessionLen)/2+1))) { // sessions ek saath shuru na hon
		return nil
	}
	for ctx.Err() == nil {
		r, err := s.do(l, "Authorize", map[string]any{"idTag": s.o.tag})
		if err != nil {
			if fatal(err) {
				return err
			}
			if !sleepCtx(ctx, s.o.idle) {
				return nil
			}
			continue
		}
		var auth idTagInfoResp
		_ = json.Unmarshal(r.payload, &auth)
		if auth.IDTagInfo.Status != "Accepted" {
			return fmt.Errorf("%w: tag %s not accepted (%q)", errSetup, s.o.tag, auth.IDTagInfo.Status)
		}

		if err := s.status(l, "Preparing"); fatal(err) {
			return err
		}
		r, err = s.do(l, "StartTransaction", map[string]any{
			"connectorId": 1, "idTag": s.o.tag, "meterStart": s.meterWh, "timestamp": nowStr()})
		if err != nil {
			if fatal(err) {
				return err
			}
			if !sleepCtx(ctx, s.o.idle) {
				return nil
			}
			continue
		}
		var start struct {
			TransactionID int `json:"transactionId"`
			idTagInfoResp
		}
		_ = json.Unmarshal(r.payload, &start)
		if start.IDTagInfo.Status != "Accepted" || start.TransactionID == 0 {
			s.col.refused.Add(1)
			_ = s.status(l, "Available")
			if !sleepCtx(ctx, s.o.idle+time.Second) {
				return nil
			}
			continue
		}
		s.openTx = start.TransactionID
		s.col.sessionsStarted.Add(1)
		if err := s.status(l, "Charging"); fatal(err) {
			return err
		}

		ticker := time.NewTicker(s.o.meterEvery)
		deadline := time.NewTimer(s.o.sessionLen)
		charging := true
		for charging {
			select {
			case <-ctx.Done():
				charging = false
			case <-deadline.C:
				charging = false
			case <-ticker.C:
				s.meterWh += 1000
				tx := s.openTx
				_, err := s.do(l, "MeterValues", map[string]any{
					"connectorId": 1, "transactionId": tx,
					"meterValue": []any{map[string]any{
						"timestamp": nowStr(),
						"sampledValue": []any{
							map[string]any{"value": strconv.Itoa(s.meterWh), "measurand": "Energy.Active.Import.Register", "unit": "Wh"},
							map[string]any{"value": "22000", "measurand": "Power.Active.Import", "unit": "W"},
						},
					}},
				})
				if fatal(err) {
					ticker.Stop()
					deadline.Stop()
					return err
				}
			}
		}
		ticker.Stop()
		deadline.Stop()

		// Test khatam hone par bhi session saaf tarah band hota hai (connection abhi khula hai)
		if err := s.status(l, "Finishing"); fatal(err) {
			return err
		}
		if _, err := s.do(l, "StopTransaction", map[string]any{
			"transactionId": s.openTx, "meterStop": s.meterWh, "timestamp": nowStr(), "idTag": s.o.tag, "reason": "Local"}); fatal(err) {
			return err
		}
		s.openTx = 0
		s.col.sessionsStopped.Add(1)
		if err := s.status(l, "Available"); fatal(err) {
			return err
		}
		if !sleepCtx(ctx, s.o.idle) {
			return nil
		}
	}
	return nil
}
