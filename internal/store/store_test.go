package store

import (
	"context"
	"os"
	"testing"

	"github.com/flappeh/forwarderbot/internal/model"
	"github.com/gotd/td/session"
)

// Needs a Postgres: set TEST_DATABASE_URL, otherwise skipped.
func testStore(t *testing.T) *Store {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	s, err := New(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func TestSessionRoundTrip(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	ss := s.SessionStorage()
	prev, err := ss.LoadSession(ctx)
	if err != nil && err != session.ErrNotFound {
		t.Fatal(err)
	}
	// Restore (or remove) the real session so tests never clobber live data.
	t.Cleanup(func() {
		if err == nil {
			_ = ss.StoreSession(ctx, prev)
		} else {
			_, _ = s.pool.Exec(ctx, `DELETE FROM kv WHERE key = 'mtproto_session'`)
		}
	})
	if err := ss.StoreSession(ctx, []byte("abc")); err != nil {
		t.Fatal(err)
	}
	got, err := ss.LoadSession(ctx)
	if err != nil || string(got) != "abc" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestRoutesAndMigrateTarget(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	const src, oldT, newT = int64(9000001), int64(-9000001), int64(-9000002)
	t.Cleanup(func() {
		_ = s.DeleteSource(ctx, src)
		_ = s.DeleteTarget(ctx, oldT)
		_ = s.DeleteTarget(ctx, newT)
	})
	if err := s.UpsertSource(ctx, model.Source{ID: src, AccessHash: 1, Title: "s"}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertTarget(ctx, model.Target{ID: oldT, Title: "t", Type: "group"}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertRoute(ctx, model.Route{SourceID: src, TargetID: oldT, Allow: []string{"a"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.MigrateTarget(ctx, oldT, newT); err != nil {
		t.Fatal(err)
	}
	r, found, err := s.GetRoute(ctx, src, newT)
	if err != nil || !found || len(r.Allow) != 1 || r.Allow[0] != "a" {
		t.Fatalf("route after migrate: %+v found=%v err=%v", r, found, err)
	}
	if _, found, _ := s.GetTarget(ctx, oldT); found {
		t.Fatal("old target still present")
	}
}

func TestAcquireSingleton(t *testing.T) {
	s := testStore(t)
	release, lost, err := s.AcquireSingleton(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-lost:
		t.Fatal("lost closed while held")
	default:
	}
	release()
	release() // idempotent
}
