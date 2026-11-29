// Package config loads runtime settings from environment variables.
package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	APIID       int           // API_ID (required)
	APIHash     string        // API_HASH (required)
	BotToken    string        // BOT_TOKEN (required)
	BotPassword string        // BOT_PASSWORD (required) — owner claim via /login <pw>
	DatabaseURL string        // DATABASE_URL (required, pgx URL)
	HealthAddr  string        // HEALTH_ADDR default ":8080"
	PollEvery   time.Duration // CATCHUP_INTERVAL default 1m
	SessionFile string        // SESSION_FILE default /data/session.json (MTProto session, shared via NFS)
}

// Load reads config from the process environment.
func Load() (Config, error) {
	return load(os.Getenv, os.ReadFile)
}

// load is Load with injectable env and file readers (for tests).
// For each NAME, NAME_FILE (if set) wins: its trimmed contents are used (Swarm secrets).
func load(getenv func(string) string, readFile func(string) ([]byte, error)) (Config, error) {
	var errs []error
	get := func(name string) string {
		if p := getenv(name + "_FILE"); p != "" {
			b, err := readFile(p)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s_FILE: %w", name, err))
				return ""
			}
			return strings.TrimSpace(string(b))
		}
		return getenv(name)
	}
	required := func(name string) string {
		v := get(name)
		if v == "" {
			errs = append(errs, fmt.Errorf("%s is required", name))
		}
		return v
	}
	orDefault := func(name, def string) string {
		if v := get(name); v != "" {
			return v
		}
		return def
	}

	var c Config
	apiID := required("API_ID")
	c.APIHash = required("API_HASH")
	c.BotToken = required("BOT_TOKEN")
	c.BotPassword = required("BOT_PASSWORD")
	c.DatabaseURL = required("DATABASE_URL")
	c.HealthAddr = orDefault("HEALTH_ADDR", ":8080")
	c.SessionFile = orDefault("SESSION_FILE", "/data/session.json")

	if apiID != "" {
		n, err := strconv.Atoi(apiID)
		if err != nil || n <= 0 {
			errs = append(errs, fmt.Errorf("API_ID must be a positive integer"))
		}
		c.APIID = n
	}

	c.PollEvery = time.Minute
	if v := get("CATCHUP_INTERVAL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			errs = append(errs, fmt.Errorf("CATCHUP_INTERVAL must be a positive duration, e.g. 2m"))
		} else {
			c.PollEvery = d
		}
	}

	if len(errs) > 0 {
		return Config{}, errors.Join(errs...)
	}
	return c, nil
}
