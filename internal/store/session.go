package store

import (
	"context"

	"github.com/gotd/td/session"
)

const sessionKey = "mtproto_session"

// SessionStorage returns a gotd session.Storage backed by the kv table.
// Legacy: the reader now uses SESSION_FILE; this is only the source for the one-time migration.
func (s *Store) SessionStorage() session.Storage { return sessionStorage{s} }

type sessionStorage struct{ s *Store }

func (ss sessionStorage) LoadSession(ctx context.Context) ([]byte, error) {
	val, found, err := ss.s.GetKV(ctx, sessionKey)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, session.ErrNotFound
	}
	return val, nil
}

func (ss sessionStorage) StoreSession(ctx context.Context, data []byte) error {
	return ss.s.SetKV(ctx, sessionKey, data)
}
