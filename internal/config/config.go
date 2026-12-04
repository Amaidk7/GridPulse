package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	AppEnv                   string
	HTTPAddr                 string
	OCPPAddr                 string
	DatabaseURL              string
	LogLevel                 string
	HeartbeatIntervalSeconds int
	KafkaBrokers             []string
}

func Load() (*Config, error) {
	loadDotEnv(".env") // run programs from the project root so this file is found

	interval, err := strconv.Atoi(getenv("OCPP_HEARTBEAT_INTERVAL_SECONDS", "30"))
	if err != nil || interval <= 0 {
		return nil, fmt.Errorf("OCPP_HEARTBEAT_INTERVAL_SECONDS must be a positive integer")
	}

	cfg := &Config{
		AppEnv:                   getenv("APP_ENV", "local"),
		HTTPAddr:                 getenv("HTTP_ADDR", ":8080"),
		OCPPAddr:                 getenv("OCPP_ADDR", ":9000"),
		DatabaseURL:              os.Getenv("DATABASE_URL"),
		LogLevel:                 getenv("LOG_LEVEL", "info"),
		HeartbeatIntervalSeconds: interval,
		KafkaBrokers:             splitCSV(getenv("KAFKA_BROKERS", "localhost:9092")),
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

// loadDotEnv is a tiny .env reader so we need no extra library.
// Real environment variables always win over the file.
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