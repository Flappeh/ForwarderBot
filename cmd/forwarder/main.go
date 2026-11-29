// Command forwarder wires config, store, bot, sender, control and reader together.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/go-telegram/bot"
	"github.com/gotd/td/session"

	"github.com/flappeh/forwarderbot/internal/config"
	"github.com/flappeh/forwarderbot/internal/control"
	"github.com/flappeh/forwarderbot/internal/health"
	"github.com/flappeh/forwarderbot/internal/reader"
	"github.com/flappeh/forwarderbot/internal/sender"
	"github.com/flappeh/forwarderbot/internal/sessionfile"
	"github.com/flappeh/forwarderbot/internal/store"
)

const shutdownTimeout = 10 * time.Second

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		addr := os.Getenv("HEALTH_ADDR")
		if addr == "" {
			addr = ":8080"
		}
		os.Exit(health.Probe(addr))
	}
	os.Exit(run())
}

func run() int {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	sigCtx, stopSig := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSig()
	ctx, cancel := context.WithCancel(sigCtx)
	defer cancel()

	cfg, err := config.Load()
	if err != nil {
		log.Error("config", "err", err)
		return 1
	}

	st, err := store.New(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Error("store", "err", err)
		return 1
	}
	defer st.Close()

	log.Info("waiting for singleton lock")
	release, lost, err := st.AcquireSingleton(ctx)
	if err != nil {
		log.Error("singleton lock", "err", err)
		return 1
	}
	defer release()

	var exitCode atomic.Int32
	go func() {
		select {
		case <-lost:
			log.Error("singleton lock lost, exiting")
			exitCode.Store(1)
			cancel()
		case <-ctx.Done():
		}
	}()
	log.Info("singleton lock acquired")

	if err := migrateSession(ctx, log, st, cfg.SessionFile); err != nil {
		log.Error("session migration", "err", err)
		return 1
	}

	b, err := bot.New(cfg.BotToken,
		bot.WithErrorsHandler(func(err error) { log.Error("bot", "err", err) }),
		bot.WithAllowedUpdates(bot.AllowedUpdates{"message", "callback_query", "my_chat_member"}),
	)
	if err != nil {
		log.Error("bot", "err", err)
		return 1
	}

	snd := sender.New(b, st, log)
	ctrl := control.New(b, st, cfg.BotPassword, log)
	rd := reader.New(cfg, st, snd, ctrl, log)
	ctrl.SetReader(rd)
	ctrl.Register()

	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		supervise(ctx, log, "bot", func(ctx context.Context) error { b.Start(ctx); return nil })
	}()
	go func() {
		defer wg.Done()
		supervise(ctx, log, "reader", func(ctx context.Context) error { return rd.Run(ctx) })
	}()
	go func() {
		defer wg.Done()
		supervise(ctx, log, "health", func(ctx context.Context) error {
			return health.Serve(ctx, cfg.HealthAddr, st)
		})
	}()

	<-ctx.Done()
	log.Info("shutting down")
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
		log.Info("stopped")
	case <-time.After(shutdownTimeout):
		log.Warn("shutdown timed out", "after", shutdownTimeout)
	}
	return int(exitCode.Load())
}

// migrateSession copies the legacy Postgres session into SESSION_FILE once, when the
// file does not exist yet. The DB row is left in place. Runs under the singleton lock.
func migrateSession(ctx context.Context, log *slog.Logger, st *store.Store, path string) error {
	fileSess := sessionfile.New(path)
	if _, err := fileSess.LoadSession(ctx); err == nil || !errors.Is(err, session.ErrNotFound) {
		return err
	}
	data, err := st.SessionStorage().LoadSession(ctx)
	if errors.Is(err, session.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := fileSess.StoreSession(ctx, data); err != nil {
		return err
	}
	log.Info("migrated mtproto session from postgres to file", "path", path)
	return nil
}

// supervise runs fn, restarting it after panics or early returns, until ctx is cancelled.
// Restart backoff doubles from 1s up to 30s.
func supervise(ctx context.Context, log *slog.Logger, name string, fn func(ctx context.Context) error) {
	backoff := time.Second
	for {
		err := safeRun(ctx, fn)
		if ctx.Err() != nil {
			return
		}
		log.Error("component stopped, restarting", "component", name, "err", err, "backoff", backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

// safeRun calls fn and converts a panic into an error.
func safeRun(ctx context.Context, fn func(ctx context.Context) error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	return fn(ctx)
}
