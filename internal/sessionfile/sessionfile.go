// Package sessionfile stores the MTProto session in a single file so every
// swarm node can read the same session from a shared (NFS) bind mount.
package sessionfile

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/gotd/td/session"
)

// Storage implements gotd session.Storage on a file.
type Storage struct{ path string }

// New returns a Storage for the file at path.
func New(path string) *Storage { return &Storage{path: path} }

// Path returns the session file path.
func (s *Storage) Path() string { return s.path }

// LoadSession returns the stored session, or session.ErrNotFound if the file is missing.
func (s *Storage) LoadSession(ctx context.Context) ([]byte, error) {
	data, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, session.ErrNotFound
	}
	return data, err
}

// StoreSession atomically replaces the session file: write temp file in the same
// dir, fsync, chmod 0600, then rename over the target. Readers never see a partial file.
func (s *Storage) StoreSession(ctx context.Context, data []byte) error {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".session-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op after a successful rename

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		return err
	}
	return os.Rename(tmpName, s.path)
}
