package sessionfile

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/gotd/td/session"
)

func TestSessionFileRoundTrip(t *testing.T) {
	ctx := context.Background()
	s := New(filepath.Join(t.TempDir(), "sub", "session.json"))

	if _, err := s.LoadSession(ctx); err != session.ErrNotFound {
		t.Fatalf("missing file: err = %v, want ErrNotFound", err)
	}

	if err := s.StoreSession(ctx, []byte("one")); err != nil {
		t.Fatalf("store: %v", err)
	}
	got, err := s.LoadSession(ctx)
	if err != nil || !bytes.Equal(got, []byte("one")) {
		t.Fatalf("load = %q, %v; want \"one\"", got, err)
	}

	if err := s.StoreSession(ctx, []byte("two")); err != nil {
		t.Fatalf("overwrite: %v", err)
	}
	got, err = s.LoadSession(ctx)
	if err != nil || !bytes.Equal(got, []byte("two")) {
		t.Fatalf("after overwrite load = %q, %v; want \"two\"", got, err)
	}

	entries, _ := os.ReadDir(filepath.Dir(s.Path()))
	if len(entries) != 1 {
		t.Errorf("leftover temp files: %d entries in dir, want 1", len(entries))
	}
}
