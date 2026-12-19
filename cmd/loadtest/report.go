package main

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ---------- Naapne wali cheezein ----------

type callRec struct {
	at     time.Time
	d      time.Duration
	action string
	kind   uint8 // 0 ok, 1 CALLERROR, 2 timeout
}

type collector struct {
	mu   sync.Mutex
	recs []callRec

	connected       atomic.Int64
	maxConnected    atomic.Int64
	connectFailures atomic.Int64
	reconnects      atomic.Int64
	unexpectedDrops atomic.Int64
	sessionsStarted atomic.Int64
	sessionsStopped atomic.Int64
	refused         atomic.Int64
	setupFailures   atomic.Int64
	totalCalls      atomic.Int64

	outMu   sync.Mutex
	outages []time.Duration
}

func (c *collector) record(action string, at time.Time, d time.Duration, kind uint8) {
	c.totalCalls.Add(1)
	c.mu.Lock()
	c.recs = append(c.recs, callRec{at: at, d: d, action: action, kind: kind})
	c.mu.Unlock()
}

func (c *collector) stationUp() {
	n := c.connected.Add(1)
	for {
		m := c.maxConnected.Load()
		if n <= m || c.maxConnected.CompareAndSwap(m, n) {
			return
		}
	}
}

func (c *collector) stationDown() { c.connected.Add(-1) }

func (c *collector) addOutage(d time.Duration) {
	c.outMu.Lock()
	c.outages = append(c.outages, d)
	c.outMu.Unlock()
}

func percentile(sorted []time.Duration, q float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(math.Ceil(q*float64(len(sorted)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

type latency struct {
	N                  int
	P50, P95, P99, Max time.Duration
}

func summarizeLatency(ds []time.Duration) latency {
	if len(ds) == 0 {
		return latency{}
	}
	sort.Slice(ds, func(i, j int) bool { return ds[i] < ds[j] })
	return latency{N: len(ds), P50: percentile(ds, .50), P95: percentile(ds, .95), P99: percentile(ds, .99), Max: ds[len(ds)-1]}
}

type windowSummary struct {
	Window                          time.Duration
	Total, OK, CallErrors, Timeouts int
	CallsPerSecond, OKPerSecond     float64
	Overall                         latency
	ByAction                        map[string]latency
}

// summarize sirf [from, to) ke andar shuru hui calls ginta hai: steady-state window.
func (c *collector) summarize(from, to time.Time) windowSummary {
	c.mu.Lock()
	recs := make([]callRec, len(c.recs))
	copy(recs, c.recs)
	c.mu.Unlock()

	ws := windowSummary{Window: to.Sub(from), ByAction: map[string]latency{}}
	var all []time.Duration
	per := map[string][]time.Duration{}
	for _, r := range recs {
		if r.at.Before(from) || !r.at.Before(to) {
			continue
		}
		ws.Total++
		switch r.kind {
		case 0:
			ws.OK++
			all = append(all, r.d)
			per[r.action] = append(per[r.action], r.d)
		case 1:
			ws.CallErrors++
		default:
			ws.Timeouts++
		}
	}
	if secs := ws.Window.Seconds(); secs > 0 {
		ws.CallsPerSecond = float64(ws.Total) / secs
		ws.OKPerSecond = float64(ws.OK) / secs
	}
	ws.Overall = summarizeLatency(all)
	for a, ds := range per {
		ws.ByAction[a] = summarizeLatency(ds)
	}
	return ws
}

// ---------- Prometheus se server ka haal ----------

type serverRow struct {
	Title string
	Label string
	Value float64
	Unit  string
	Err   string
}

type promSample struct {
	label string
	value float64
}

func promVector(client *http.Client, base, expr string) ([]promSample, error) {
	resp, err := client.Get(base + "/api/v1/query?query=" + url.QueryEscape(expr))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var body struct {
		Status string `json:"status"`
		Error  string `json:"error"`
		Data   struct {
			Result []struct {
				Metric map[string]string `json:"metric"`
				Value  []any             `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, err
	}
	if body.Status != "success" {
		return nil, fmt.Errorf("prometheus: %s", body.Error)
	}
	var out []promSample
	for _, r := range body.Data.Result {
		if len(r.Value) < 2 {
			continue
		}
		s, _ := r.Value[1].(string)
		v, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			continue
		}
		var keys []string
		for k, val := range r.Metric {
			if k != "__name__" {
				keys = append(keys, k+"="+val)
			}
		}
		sort.Strings(keys)
		out = append(out, promSample{label: strings.Join(keys, ","), value: v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].label < out[j].label })
	return out, nil
}

// queryServer window ke seconds ke hisaab se saare server-side numbers poochta hai.
func queryServer(base string, windowSec int) []serverRow {
	w := fmt.Sprintf("%ds", windowSec)
	type q struct{ title, expr, unit string }
	hq := func(quant, metric, sel string) string {
		return fmt.Sprintf("histogram_quantile(%s, sum by (le) (rate(%s_bucket%s[%s])))", quant, metric, sel, w)
	}
	queries := []q{
		{"Peak OCPP connections (server view)", fmt.Sprintf("max_over_time(ocpp_connections_active[%s])", w), ""},
		{"OCPP messages handled per second (avg)", fmt.Sprintf("sum(rate(ocpp_messages_total[%s]))", w), "msg/s"},
		{"OCPP handling p50 (server)", hq("0.50", "ocpp_message_duration_seconds", ""), "s"},
		{"OCPP handling p95 (server)", hq("0.95", "ocpp_message_duration_seconds", ""), "s"},
		{"OCPP handling p99 (server)", hq("0.99", "ocpp_message_duration_seconds", ""), "s"},
		{"DB statement p50 (gateway)", hq("0.50", "db_query_duration_seconds", `{job="ocpp-gateway"}`), "s"},
		{"DB statement p95 (gateway)", hq("0.95", "db_query_duration_seconds", `{job="ocpp-gateway"}`), "s"},
		{"DB statement p99 (gateway)", hq("0.99", "db_query_duration_seconds", `{job="ocpp-gateway"}`), "s"},
		{"Peak DB pool in use (gateway)", fmt.Sprintf(`max_over_time(db_pool_acquired_connections{service="ocpp-gateway"}[%s])`, w), "conns"},
		{"DB pool max (gateway)", `db_pool_max_connections{service="ocpp-gateway"}`, "conns"},
		{"Times a caller waited for a free DB connection", fmt.Sprintf(`increase(db_pool_empty_acquires{service="ocpp-gateway"}[%s])`, w), "waits"},
		{"Events published to Kafka per second", fmt.Sprintf("sum(rate(outbox_published_total[%s]))", w), "events/s"},
		{"Events processed OK per second", fmt.Sprintf(`sum by (consumer) (rate(events_handled_total{outcome="ok"}[%s]))`, w), "events/s"},
		{"Peak outbox pending", fmt.Sprintf("max(max_over_time(outbox_pending[%s]))", w), "events"},
		{"Peak age of oldest pending outbox event", fmt.Sprintf("max(max_over_time(outbox_oldest_pending_age_seconds[%s]))", w), "s"},
		{"Peak consumer lag", fmt.Sprintf("max by (group) (max_over_time(kafka_consumer_lag[%s]))", w), "records"},
		{"Average CPU by process", fmt.Sprintf("sum by (job) (rate(process_cpu_seconds_total[%s]))", w), "cores"},
		{"Peak memory by process", fmt.Sprintf("max by (job) (max_over_time(process_resident_memory_bytes[%s])) / 1048576", w), "MiB"},
		{"Connections closed for policy reasons", fmt.Sprintf("sum by (reason) (increase(ocpp_policy_closes_total[%s]))", w), "closes"},
	}
	client := &http.Client{Timeout: 10 * time.Second}
	var rows []serverRow
	for _, qq := range queries {
		res, err := promVector(client, base, qq.expr)
		if err != nil {
			rows = append(rows, serverRow{Title: qq.title, Err: err.Error()})
			continue
		}
		if len(res) == 0 {
			rows = append(rows, serverRow{Title: qq.title, Err: "no data"})
			continue
		}
		for _, s := range res {
			rows = append(rows, serverRow{Title: qq.title, Label: s.label, Value: s.value, Unit: qq.unit})
		}
	}
	return rows
}

// ---------- Report ----------

func ms(d time.Duration) string { return fmt.Sprintf("%.1f ms", float64(d)/float64(time.Millisecond)) }

func fmtServer(r serverRow) string {
	if r.Err != "" {
		return "n/a (" + r.Err + ")"
	}
	if r.Unit == "s" {
		return fmt.Sprintf("%.1f ms", r.Value*1000)
	}
	return strings.TrimSpace(fmt.Sprintf("%.2f %s", r.Value, r.Unit))
}

func writeReport(o *options, startedAt time.Time, ws windowSummary, col *collector, server []serverRow, interrupted bool) (string, error) {
	col.outMu.Lock()
	outs := append([]time.Duration(nil), col.outages...)
	col.outMu.Unlock()
	sort.Slice(outs, func(i, j int) bool { return outs[i] < outs[j] })

	var b strings.Builder
	title := fmt.Sprintf("%d stations", o.stations)
	if o.label != "" {
		title += " (" + o.label + ")"
	}
	fmt.Fprintf(&b, "# Load test: %s\n\n", title)
	fmt.Fprintf(&b, "Run started: %s\n\n", startedAt.Format("2006-01-02 15:04:05 MST"))
	if interrupted {
		b.WriteString("> **Interrupted early (Ctrl+C): numbers below cover only part of the planned window.**\n\n")
	}

	b.WriteString("## Setup\n\n| Item | Value |\n|---|---|\n")
	fmt.Fprintf(&b, "| Machine (as described by the tester) | %s |\n", orDash(o.machine))
	fmt.Fprintf(&b, "| Go / OS / logical CPUs | %s / %s-%s / %d |\n", runtime.Version(), runtime.GOOS, runtime.GOARCH, runtime.NumCPU())
	fmt.Fprintf(&b, "| Stations | %d (ramped in over %s, then %s warm-up, not measured) |\n", o.stations, o.ramp, o.warmup)
	fmt.Fprintf(&b, "| Measured steady window | %s (actual %.0fs) |\n", o.duration, ws.Window.Seconds())
	fmt.Fprintf(&b, "| Heartbeat every | %s |\n", o.heartbeat)
	if o.noSessions {
		b.WriteString("| Charging sessions | disabled |\n")
	} else {
		fmt.Fprintf(&b, "| MeterValues every | %s |\n| Session length | %s (idle %s between sessions) |\n", o.meterEvery, o.sessionLen, o.idle)
	}
	fmt.Fprintf(&b, "| Gateway URL | %s |\n", o.url)
	fmt.Fprintf(&b, "| Environment seen by this terminal | LOG_LEVEL=%s, TRACE_SAMPLE_RATIO=%s, DB_MAX_CONNS=%s |\n",
		orDash(os.Getenv("LOG_LEVEL")), orDash(os.Getenv("TRACE_SAMPLE_RATIO")), orDash(os.Getenv("DB_MAX_CONNS")))
	fmt.Fprintf(&b, "| Notes | %s |\n\n", orDash(o.label))
	fmt.Fprintf(&b, "Reproduce: `go run ./cmd/loadtest -stations %d -duration %s -ramp %s -warmup %s -heartbeat %s -meter-interval %s -session-length %s -idle %s`%s\n\n",
		o.stations, o.duration, o.ramp, o.warmup, o.heartbeat, o.meterEvery, o.sessionLen, o.idle, map[bool]string{true: " -no-sessions", false: ""}[o.noSessions])

	b.WriteString("## Result (measured by the load generator)\n\n| Metric | Value |\n|---|---|\n")
	fmt.Fprintf(&b, "| Peak connected stations | %d of %d |\n", col.maxConnected.Load(), o.stations)
	fmt.Fprintf(&b, "| Connect / boot failures | %d |\n", col.connectFailures.Load())
	fmt.Fprintf(&b, "| Unexpected disconnects | %d |\n", col.unexpectedDrops.Load())
	fmt.Fprintf(&b, "| Successful reconnects | %d |\n", col.reconnects.Load())
	if len(outs) > 0 {
		fmt.Fprintf(&b, "| Outage per reconnecting station (p50 / p95 / max) | %s / %s / %s |\n",
			ms(percentile(outs, .5)), ms(percentile(outs, .95)), ms(outs[len(outs)-1]))
	}
	fmt.Fprintf(&b, "| Calls in window (total / ok / CALLERROR / timeout) | %d / %d / %d / %d |\n", ws.Total, ws.OK, ws.CallErrors, ws.Timeouts)
	fmt.Fprintf(&b, "| **Throughput in window** | **%.1f calls/s** (ok: %.1f/s) |\n", ws.CallsPerSecond, ws.OKPerSecond)
	fmt.Fprintf(&b, "| Sessions started / stopped (whole run) | %d / %d |\n", col.sessionsStarted.Load(), col.sessionsStopped.Load())
	fmt.Fprintf(&b, "| StartTransaction refused (e.g. leftover session) | %d |\n", col.refused.Load())
	fmt.Fprintf(&b, "| Stations that gave up (setup problem) | %d |\n\n", col.setupFailures.Load())

	b.WriteString("### Round-trip latency seen by the station (successful calls, steady window)\n\n")
	b.WriteString("| Action | Count | p50 | p95 | p99 | max |\n|---|---|---|---|---|---|\n")
	fmt.Fprintf(&b, "| **all** | %d | %s | %s | %s | %s |\n", ws.Overall.N, ms(ws.Overall.P50), ms(ws.Overall.P95), ms(ws.Overall.P99), ms(ws.Overall.Max))
	var names []string
	for a := range ws.ByAction {
		names = append(names, a)
	}
	sort.Strings(names)
	for _, a := range names {
		l := ws.ByAction[a]
		fmt.Fprintf(&b, "| %s | %d | %s | %s | %s | %s |\n", a, l.N, ms(l.P50), ms(l.P95), ms(l.P99), ms(l.Max))
	}

	b.WriteString("\n## Server side (Prometheus, same window)\n\n")
	if len(server) == 0 {
		b.WriteString("Not collected (`-prom` empty or Prometheus unreachable).\n")
	} else {
		b.WriteString("| Metric | Series | Value |\n|---|---|---|\n")
		for _, r := range server {
			fmt.Fprintf(&b, "| %s | %s | %s |\n", r.Title, orDash(r.Label), fmtServer(r))
		}
	}
	b.WriteString("\n## Reading these numbers honestly\n\n")
	b.WriteString("- Valid only for this machine, these settings and this software version. Do not quote them for any other setup.\n")
	b.WriteString("- Latency is a round trip from the load generator on the same machine: it includes the gateway, database writes and the loopback network, not a real network.\n")
	b.WriteString("- Any CALLERROR, timeout, failed connect or refused start in the table above should be explained before the run is used as evidence.\n")

	if err := os.MkdirAll(o.outDir, 0o755); err != nil {
		return "", err
	}
	stamp := startedAt.Format("20060102-150405")
	base := filepath.Join(o.outDir, fmt.Sprintf("%s-%dstations", stamp, o.stations))
	mdPath := base + ".md"
	if err := os.WriteFile(mdPath, []byte(b.String()), 0o644); err != nil {
		return "", err
	}
	raw, _ := json.MarshalIndent(map[string]any{
		"options": o, "window": ws, "server": server,
		"peak_connected": col.maxConnected.Load(), "connect_failures": col.connectFailures.Load(),
		"unexpected_drops": col.unexpectedDrops.Load(), "reconnects": col.reconnects.Load(),
	}, "", "  ")
	_ = os.WriteFile(base+".json", raw, 0o644)
	return mdPath, nil
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}
