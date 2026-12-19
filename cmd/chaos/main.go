package main

import (
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

var base, station, password string

func dial(user, pass string, subproto bool) (*websocket.Conn, *http.Response, error) {
	d := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	if subproto {
		d.Subprotocols = []string{"ocpp1.6"}
	}
	h := http.Header{}
	h.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(user+":"+pass)))
	return d.Dial(base+"/"+user, h)
}

// next ek frame padhta hai, ya batata hai ki connection kaise khatam hua.
func next(c *websocket.Conn, timeout time.Duration) (text, end string) {
	_ = c.SetReadDeadline(time.Now().Add(timeout))
	_, data, err := c.ReadMessage()
	if err == nil {
		return string(data), ""
	}
	var ce *websocket.CloseError
	if errors.As(err, &ce) {
		return "", fmt.Sprintf("closed %d", ce.Code)
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "", "silent"
	}
	return "", "dropped (reset/EOF)"
}

// alive: connection abhi bhi kaam karta hai? (Heartbeat ka jawab aana chahiye)
func alive(c *websocket.Conn) bool {
	if err := c.WriteMessage(websocket.TextMessage, []byte(`[2,"alive-check","Heartbeat",{}]`)); err != nil {
		return false
	}
	for i := 0; i < 20; i++ {
		text, end := next(c, 3*time.Second)
		if end != "" {
			return false
		}
		if strings.HasPrefix(text, `[3,"alive-check"`) {
			return true
		}
	}
	return false
}

type result struct {
	name, expect, observed string
	pass                   bool
	info                   bool
}

// Galat frame bhejo: CALLERROR aana chahiye aur connection zinda rehna chahiye.
func rejectedButAlive(name, raw string) result {
	r := result{name: name, expect: "CALLERROR reply, connection stays usable"}
	c, _, err := dial(station, password, true)
	if err != nil {
		r.observed = "dial failed: " + err.Error()
		return r
	}
	defer c.Close()
	_ = c.WriteMessage(websocket.TextMessage, []byte(raw))
	text, end := next(c, 3*time.Second)
	switch {
	case end != "":
		r.observed = "connection ended: " + end
	case !strings.HasPrefix(text, "[4,"):
		r.observed = "not a CALLERROR: " + truncate(text)
	case !alive(c):
		r.observed = "CALLERROR sent, but connection no longer works"
	default:
		r.observed = "CALLERROR " + errCode(text) + "; connection still works"
		r.pass = true
	}
	return r
}

// Aisa frame jiske baad server ko connection band karna chahiye.
func mustClose(name, expect string, okEnds []string, send func(c *websocket.Conn)) result {
	r := result{name: name, expect: expect}
	c, _, err := dial(station, password, true)
	if err != nil {
		r.observed = "dial failed: " + err.Error()
		return r
	}
	defer c.Close()
	send(c)
	end := "no close within 5s"
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		_, e := next(c, 2*time.Second)
		if e != "" && e != "silent" {
			end = e
			break
		}
	}
	r.observed = end
	for _, ok := range okEnds {
		if strings.HasPrefix(end, ok) {
			r.pass = true
		}
	}
	return r
}

func errCode(text string) string {
	parts := strings.SplitN(text, ",", 4)
	if len(parts) >= 3 {
		return strings.Trim(parts[2], `" `)
	}
	return "?"
}

func truncate(s string) string {
	if len(s) > 80 {
		return s[:80] + "..."
	}
	return s
}

func main() {
	flag.StringVar(&base, "url", "ws://localhost:9000/ocpp", "gateway base URL")
	flag.StringVar(&station, "station", "CP-LT-0900", "a seeded station used for the attacks")
	flag.StringVar(&password, "password", "secret123", "its password")
	metricsURL := flag.String("metrics", "http://127.0.0.1:9102/metrics", "gateway metrics (printed at the end; empty = skip)")
	flag.Parse()

	var results []result

	// ---- Connection hi na bane ----
	{
		r := result{name: "wrong password", expect: "HTTP 401"}
		_, resp, err := dial(station, "definitely-wrong", true)
		if err != nil && resp != nil {
			r.observed = fmt.Sprintf("HTTP %d", resp.StatusCode)
			r.pass = resp.StatusCode == http.StatusUnauthorized
		} else {
			r.observed = "connected (!)"
		}
		results = append(results, r)

		r = result{name: "unknown station", expect: "HTTP 401"}
		_, resp, err = dial("CP-NOPE-9999", "x", true)
		if err != nil && resp != nil {
			r.observed = fmt.Sprintf("HTTP %d", resp.StatusCode)
			r.pass = resp.StatusCode == http.StatusUnauthorized
		} else {
			r.observed = "connected (!)"
		}
		results = append(results, r)

		r = result{name: "no ocpp1.6 subprotocol", expect: "(informational)", info: true}
		c, resp, err := dial(station, password, false)
		switch {
		case err != nil && resp != nil:
			r.observed = fmt.Sprintf("refused with HTTP %d", resp.StatusCode)
		case err != nil:
			r.observed = "dial failed: " + err.Error()
		default:
			r.observed = "accepted (server does not insist on the subprotocol)"
			c.Close()
		}
		results = append(results, r)
	}

	// ---- Galat frame: reject ho, connection zinda rahe ----
	results = append(results,
		rejectedButAlive("invalid JSON", `this is not json`),
		rejectedButAlive("JSON but not an array", `{"a":1}`),
		rejectedButAlive("array too short", `[2,"x"]`),
		rejectedButAlive("unknown message type 9", `[9,"x","Heartbeat",{}]`),
		rejectedButAlive("message id 60 chars long", `[2,"`+strings.Repeat("a", 60)+`","Heartbeat",{}]`),
		rejectedButAlive("unknown action", `[2,"x","DropAllTables",{}]`),
		rejectedButAlive("BootNotification with empty payload", `[2,"x","BootNotification",{}]`),
		rejectedButAlive("StartTransaction missing every field", `[2,"x","StartTransaction",{}]`),
		rejectedButAlive("StartTransaction negative meterStart", `[2,"x","StartTransaction",{"connectorId":1,"idTag":"TAG-DRIVER-1","meterStart":-5,"timestamp":"2026-01-01T00:00:00Z"}]`),
		rejectedButAlive("MeterValues with text instead of number", `[2,"x","MeterValues",{"connectorId":1,"meterValue":[{"timestamp":"2026-01-01T00:00:00Z","sampledValue":[{"value":"abc","measurand":"Energy.Active.Import.Register","unit":"Wh"}]}]}]`),
	)

	// ---- Connection band hona chahiye ----
	results = append(results,
		mustClose("binary frame", "close 1003", []string{"closed 1003"}, func(c *websocket.Conn) {
			_ = c.WriteMessage(websocket.BinaryMessage, []byte(`[2,"1","Heartbeat",{}]`))
		}),
		mustClose("70 KB frame", "close 1009 (or connection dropped)", []string{"closed 1009", "dropped"}, func(c *websocket.Conn) {
			pad := strings.Repeat("A", 70*1024)
			_ = c.WriteMessage(websocket.TextMessage, []byte(`[2,"1","Heartbeat",{"pad":"`+pad+`"}]`))
		}),
		mustClose("12 invalid frames in a row", "close 1008", []string{"closed 1008"}, func(c *websocket.Conn) {
			for i := 0; i < 12; i++ {
				_ = c.WriteMessage(websocket.TextMessage, []byte("garbage"))
			}
		}),
		mustClose("flood: 300 heartbeats at once", "close 1008", []string{"closed 1008"}, func(c *websocket.Conn) {
			for i := 0; i < 300; i++ {
				if err := c.WriteMessage(websocket.TextMessage, []byte(fmt.Sprintf(`[2,"f%d","Heartbeat",{}]`, i))); err != nil {
					return
				}
			}
		}),
	)

	// ---- Hamlon ke baad server theek hai? ----
	{
		r := result{name: "normal heartbeat after all attacks", expect: "works"}
		c, _, err := dial(station, password, true)
		if err != nil {
			r.observed = "dial failed: " + err.Error()
		} else {
			r.pass = alive(c)
			r.observed = map[bool]string{true: "works", false: "no reply"}[r.pass]
			c.Close()
		}
		results = append(results, r)
	}

	fails := 0
	fmt.Printf("\n%-44s %-6s %-40s %s\n", "SCENARIO", "RESULT", "EXPECTED", "OBSERVED")
	for _, r := range results {
		res := "PASS"
		switch {
		case r.info:
			res = "INFO"
		case !r.pass:
			res = "FAIL"
			fails++
		}
		fmt.Printf("%-44s %-6s %-40s %s\n", r.name, res, r.expect, r.observed)
	}

	if *metricsURL != "" {
		fmt.Println("\ngateway metrics after the attacks:")
		if resp, err := http.Get(*metricsURL); err == nil {
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			for _, line := range strings.Split(string(body), "\n") {
				if strings.HasPrefix(line, "ocpp_policy_closes_total") || strings.HasPrefix(line, "ocpp_invalid_frames_total") ||
					strings.HasPrefix(line, "ocpp_auth_failures_total") || strings.HasPrefix(line, "ocpp_connections_active") {
					fmt.Println("  " + line)
				}
			}
		} else {
			fmt.Println("  could not read metrics:", err)
		}
	}
	if fails > 0 {
		fmt.Printf("\n%d scenario(s) FAILED: a FAIL is a finding, not noise. Send me this table.\n", fails)
		os.Exit(1)
	}
}
