// Package config reads process configuration from the environment.
package config

import (
	"os"
	"strconv"
	"time"
)

// Config holds settings shared by the API, worker, migrate, and seed commands.
type Config struct {
	HTTPAddr            string
	DatabaseURL         string // hotel_app runtime role
	PlatformDatabaseURL string // hotel_platform role
	MigrationURL        string // hotel_migrator role
	RedisURL            string // optional
	CookieSecure        bool
	SessionTTL          time.Duration
	LogLevel            string
	WorkerPollInterval  time.Duration
	WorkerBatchSize     int
	LookupRateLimit     int // reservation lookups per IP per window
	LookupRateWindow    time.Duration
	LoginRateLimit      int
	RegisterRateLimit   int // business registrations per IP per hour
}

// Load reads the environment with development defaults matching docker-compose.yml.
func Load() Config {
	return Config{
		HTTPAddr:            env("HTTP_ADDR", ":8080"),
		DatabaseURL:         env("DATABASE_URL", "postgres://hotel_app:hotel_app@localhost:5432/hotel?sslmode=disable"),
		PlatformDatabaseURL: env("PLATFORM_DATABASE_URL", "postgres://hotel_platform:hotel_platform@localhost:5432/hotel?sslmode=disable"),
		MigrationURL:        env("MIGRATION_DATABASE_URL", "postgres://hotel_migrator:hotel_migrator@localhost:5432/hotel?sslmode=disable"),
		RedisURL:            env("REDIS_URL", ""),
		CookieSecure:        envBool("COOKIE_SECURE", false),
		SessionTTL:          envDuration("SESSION_TTL", 12*time.Hour),
		LogLevel:            env("LOG_LEVEL", "info"),
		WorkerPollInterval:  envDuration("WORKER_POLL_INTERVAL", time.Second),
		WorkerBatchSize:     envInt("WORKER_BATCH_SIZE", 20),
		LookupRateLimit:     envInt("LOOKUP_RATE_LIMIT", 10),
		LookupRateWindow:    envDuration("LOOKUP_RATE_WINDOW", time.Minute),
		LoginRateLimit:      envInt("LOGIN_RATE_LIMIT", 20),
		RegisterRateLimit:   envInt("REGISTER_RATE_LIMIT", 20),
	}
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func envBool(k string, def bool) bool {
	if v, err := strconv.ParseBool(os.Getenv(k)); err == nil {
		return v
	}
	return def
}

func envInt(k string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(k)); err == nil {
		return v
	}
	return def
}

func envDuration(k string, def time.Duration) time.Duration {
	if v, err := time.ParseDuration(os.Getenv(k)); err == nil {
		return v
	}
	return def
}
