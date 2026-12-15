package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
)

type options struct {
	url, prefix, password, tag, promURL, machine, outDir, label string
	stations, first ,width                                              int
	duration, ramp, warmup, heartbeat, meterEvery                time.Duration
	sessionLen, idle, drain                                      time.Duration
	noSessions                                                   bool
	seed                                                         int64
}

func main() {
	var o options
	flag.StringVar(&o.url, "url", "ws://localhost:9000/ocpp", "gateway base URL (station code is appended)")
	flag.StringVar(&o.prefix, "prefix", "CP-LT-", "station code prefix")
	flag.IntVar(&o.first, "first", 1, "number of the first station (CP-LT-0001)")
	flag.IntVar(&o.stations, "stations", 10, "number of simulated stations")
	flag.IntVar(&o.width, "width", 4, "digits in the station number (CP-LT-0001 has 4, CP-DEL-001 has 3)")
	flag.StringVar(&o.password, "password", "secret123", "station password")
	flag.StringVar(&o.tag, "tag", "TAG-DRIVER-1", "RFID tag used for sessions")
	flag.DurationVar(&o.duration, "duration", 2*time.Minute, "measured steady-state window")
	flag.DurationVar(&o.ramp, "ramp", 20*time.Second, "time over which stations connect")
	flag.DurationVar(&o.warmup, "warmup", 10*time.Second, "settle time after the ramp (not measured)")
	flag.DurationVar(&o.heartbeat, "heartbeat", 10*time.Second, "heartbeat interval")
	flag.DurationVar(&o.meterEvery, "meter-interval", 5*time.Second, "MeterValues interval during a session")
	flag.DurationVar(&o.sessionLen, "session-length", 60*time.Second, "length of each charging session")
	flag.DurationVar(&o.idle, "idle", 2*time.Second, "pause between sessions")
	flag.DurationVar(&o.drain, "drain", 30*time.Second, "max time to close open sessions at the end")
	flag.BoolVar(&o.noSessions, "no-sessions", false, "only connect and send heartbeats")
	flag.StringVar(&o.promURL, "prom", "http://localhost:9090", "Prometheus URL for server-side numbers (empty = skip)")
	flag.StringVar(&o.machine, "machine", "", "describe the machine, e.g. 'Ryzen 5 5600H, 16 GB, Windows 11, Docker Desktop'")
	flag.StringVar(&o.label, "label", "", "free-text note stored in the report")
	flag.StringVar(&o.outDir, "out", "docs/load-tests", "report directory")
	flag.Int64Var(&o.seed, "seed", 1, "random seed (stagger of heartbeats and sessions)")
	flag.Parse()

	if o.stations < 1 || o.stations > 1000 {
		fmt.Println("-stations must be between 1 and 1000 (the seed creates 1000)")
		os.Exit(2)
	}
	if o.heartbeat <= 0 || o.meterEvery <= 0 || o.sessionLen <= 0 {
		fmt.Println("intervals must be positive")
		os.Exit(2)
	}

	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	runCtx, cancelRun := context.WithCancel(sigCtx)
	defer cancelRun()

	col := &collector{}
	startedAt := time.Now()
	steadyStart := startedAt.Add(o.ramp + o.warmup)
	steadyEnd := steadyStart.Add(o.duration)

	fmt.Printf("load test: %d stations, ramp %s, warmup %s, measured window %s\n", o.stations, o.ramp, o.warmup, o.duration)

	var wg sync.WaitGroup
	for i := 0; i < o.stations; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			runStation(runCtx, &o, col, i, startedAt)
		}(i)
	}

	go func() { // har 5 second mein ek line
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		var last int64
		for {
			select {
			case <-runCtx.Done():
				return
			case <-t.C:
				total := col.totalCalls.Load()
				fmt.Printf("[%4.0fs] connected=%d/%d calls/s(last 5s)=%.0f drops=%d connect_failures=%d sessions=%d\n",
					time.Since(startedAt).Seconds(), col.connected.Load(), o.stations,
					float64(total-last)/5, col.unexpectedDrops.Load(), col.connectFailures.Load(),
					col.sessionsStarted.Load()-col.sessionsStopped.Load())
				last = total
			}
		}
	}()

	// steady window ke ant tak ruko
	select {
	case <-time.After(time.Until(steadyEnd)):
	case <-runCtx.Done():
	}
	interrupted := runCtx.Err() != nil

	// Prometheus ko aakhri scrape karne do (5s interval), load abhi bhi chal raha hai
	var server []serverRow
	if !interrupted && o.promURL != "" {
		sleepCtx(runCtx, 7*time.Second)
		server = queryServer(o.promURL, int(o.duration.Seconds())+7)
	}
	summary := col.summarize(steadyStart, steadyEnd)

	// ab saaf tarah band karo: open sessions ko StopTransaction
	fmt.Println("stopping stations (closing open sessions)...")
	cancelRun()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(o.drain):
		fmt.Println("drain timeout: some sessions may still be open in the database")
	}

	path, err := writeReport(&o, startedAt, summary, col, server, interrupted)
	if err != nil {
		fmt.Println("could not write report:", err)
		os.Exit(1)
	}
	fmt.Printf("\npeak connected: %d/%d   calls in window: %d (ok %d, CALLERROR %d, timeout %d)\n",
		col.maxConnected.Load(), o.stations, summary.Total, summary.OK, summary.CallErrors, summary.Timeouts)
	fmt.Printf("throughput: %.1f calls/s   latency p50/p95/p99: %s / %s / %s\n",
		summary.CallsPerSecond, ms(summary.Overall.P50), ms(summary.Overall.P95), ms(summary.Overall.P99))
	fmt.Println("report:", path)
}