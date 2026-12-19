package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	AppEnv       string
	HTTPAddr     string
	LiveAddr     string // live dashboard stream (SSE)
	RedisAddr    string
	CookieSecure bool // HTTPS par true karo
	OCPPAddr     string
	DatabaseURL  string
	LogLevel     string
	KafkaBrokers []string

	HeartbeatIntervalSeconds int // station ko kitne second mein heartbeat bhejna hai
	HeartbeatGraceSeconds    int // itne second heartbeat na aaye to station offline + alert
	SessionStaleSeconds      int // active session mein itne second meter update na aaye to alert
	StormWindowSeconds       int // reconnect storm ki gintI ki khidki
	StormThreshold           int // is khidki mein itne connects ya zyada = storm
	MonitorIntervalSeconds   int // monitor kitni der mein check chalaye

	SmartChargingIntervalSeconds  int // smart-charging worker kitni der mein site evaluate kare
	ReservationNoShowGraceSeconds int // reservation start ke itne second baad bhi session na aaye to no-show
}

func Load() (*Config, error) {
	loadDotEnv(".env") // programs project root se chalao taaki ye file mile

	cfg := &Config{
		AppEnv:       getenv("APP_ENV", "local"),
		HTTPAddr:     getenv("HTTP_ADDR", ":8080"),
		OCPPAddr:     getenv("OCPP_ADDR", ":9000"),
		LiveAddr:     getenv("LIVE_ADDR", ":8081"),
		RedisAddr:    getenv("REDIS_ADDR", "localhost:6379"),
		CookieSecure: getenv("COOKIE_SECURE", "false") == "true",
		DatabaseURL:  os.Getenv("DATABASE_URL"),
		LogLevel:     getenv("LOG_LEVEL", "info"),
		KafkaBrokers: splitCSV(getenv("KAFKA_BROKERS", "localhost:9092")),
	}

	ints := []struct {
		dst *int
		key string
		def int
	}{
		{&cfg.HeartbeatIntervalSeconds, "OCPP_HEARTBEAT_INTERVAL_SECONDS", 30},
		{&cfg.HeartbeatGraceSeconds, "OCPP_HEARTBEAT_GRACE_SECONDS", 180},
		{&cfg.SessionStaleSeconds, "SESSION_STALE_SECONDS", 300},
		{&cfg.StormWindowSeconds, "STORM_WINDOW_SECONDS", 300},
		{&cfg.StormThreshold, "STORM_THRESHOLD", 5},
		{&cfg.MonitorIntervalSeconds, "MONITOR_INTERVAL_SECONDS", 10},
		{&cfg.SmartChargingIntervalSeconds, "SMART_CHARGING_INTERVAL_SECONDS", 5},
		{&cfg.ReservationNoShowGraceSeconds, "RESERVATION_NOSHOW_GRACE_SECONDS", 900},
	}
	for _, i := range ints {
		v, err := strconv.Atoi(getenv(i.key, strconv.Itoa(i.def)))
		if err != nil || v <= 0 {
			return nil, fmt.Errorf("%s must be a positive integer", i.key)
		}
		*i.dst = v
	}

	if cfg.DatabaseURL == "" {
		return nil, fmt.Errorf("DATABASE_URL is required")
	}
	return cfg, nil
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func splitCSV(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// loadDotEnv: chhota .env reader. Asli environment variables hamesha jeette hain.
func loadDotEnv(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.Trim(strings.TrimSpace(value), `"`)
		if os.Getenv(key) == "" {
			_ = os.Setenv(key, value)
		}
	}
}
