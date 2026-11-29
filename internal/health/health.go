// Package health serves the /healthz endpoint and provides the healthcheck probe.
package health

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"

	"github.com/flappeh/forwarderbot/internal/model"
)

// Serve blocks serving GET /healthz on addr until ctx is done.
// /healthz returns 200 "ok" when the store answers Ping within 2s, else 503.
func Serve(ctx context.Context, addr string, st model.Store) error {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		pctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := st.Ping(pctx); err != nil {
			http.Error(w, "unhealthy", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
		return nil
	case err := <-errc:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

// Probe GETs /healthz on the local port of addr (e.g. ":8080") and returns 0 if healthy, 1 otherwise.
func Probe(addr string) int {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		port = addr
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://127.0.0.1:" + port + "/healthz")
	if err != nil {
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}
