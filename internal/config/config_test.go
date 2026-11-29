package config

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func fakeEnv(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func validEnv() map[string]string {
	return map[string]string{
		"API_ID":       "12345",
		"API_HASH":     "hash",
		"BOT_TOKEN":    "token",
		"BOT_PASSWORD": "pw",
		"DATABASE_URL": "postgres://x",
	}
}

func noFile(string) ([]byte, error) { return nil, errors.New("no file") }

func TestLoadDefaults(t *testing.T) {
	c, err := load(fakeEnv(validEnv()), noFile)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if c.APIID != 12345 || c.APIHash != "hash" || c.BotToken != "token" ||
		c.BotPassword != "pw" || c.DatabaseURL != "postgres://x" {
		t.Errorf("required fields wrong: %+v", c)
	}
	if c.HealthAddr != ":8080" {
		t.Errorf("HealthAddr = %q, want :8080", c.HealthAddr)
	}
	if c.PollEvery != time.Minute {
		t.Errorf("PollEvery = %v, want 1m", c.PollEvery)
	}
	if c.SessionFile != "/data/session.json" {
		t.Errorf("SessionFile = %q, want /data/session.json", c.SessionFile)
	}
}

func TestLoadOverrides(t *testing.T) {
	m := validEnv()
	m["HEALTH_ADDR"] = ":9090"
	m["CATCHUP_INTERVAL"] = "30s"
	m["SESSION_FILE"] = "/tmp/s.json"
	c, err := load(fakeEnv(m), noFile)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if c.HealthAddr != ":9090" || c.PollEvery != 30*time.Second || c.SessionFile != "/tmp/s.json" {
		t.Errorf("overrides not applied: %+v", c)
	}
}

func TestLoadMissingRequired(t *testing.T) {
	m := validEnv()
	delete(m, "BOT_TOKEN")
	delete(m, "DATABASE_URL")
	_, err := load(fakeEnv(m), noFile)
	if err == nil {
		t.Fatal("expected error")
	}
	for _, want := range []string{"BOT_TOKEN is required", "DATABASE_URL is required"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q missing %q", err, want)
		}
	}
}

func TestLoadInvalidValues(t *testing.T) {
	tests := map[string]string{
		"API_ID":           "abc",
		"CATCHUP_INTERVAL": "soon",
	}
	for k, v := range tests {
		m := validEnv()
		m[k] = v
		if _, err := load(fakeEnv(m), noFile); err == nil {
			t.Errorf("%s=%q: expected error", k, v)
		}
	}
	m := validEnv()
	m["CATCHUP_INTERVAL"] = "-1m"
	if _, err := load(fakeEnv(m), noFile); err == nil {
		t.Error("negative CATCHUP_INTERVAL: expected error")
	}
}

func TestLoadFileSecret(t *testing.T) {
	m := validEnv()
	delete(m, "BOT_TOKEN")
	m["BOT_TOKEN_FILE"] = "/run/secrets/tg_bot_token"
	readFile := func(p string) ([]byte, error) {
		if p != "/run/secrets/tg_bot_token" {
			return nil, os.ErrNotExist
		}
		return []byte("  secret-token\n"), nil
	}
	c, err := load(fakeEnv(m), readFile)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if c.BotToken != "secret-token" {
		t.Errorf("BotToken = %q, want trimmed file contents", c.BotToken)
	}
}

func TestLoadFileSecretReadError(t *testing.T) {
	m := validEnv()
	m["API_HASH_FILE"] = "/missing"
	delete(m, "API_HASH")
	if _, err := load(fakeEnv(m), noFile); err == nil {
		t.Error("expected error when secret file unreadable")
	}
}
