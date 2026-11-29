package store

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// singletonLockID is the advisory lock key guarding the single active instance.
const singletonLockID = 727274

// AcquireSingleton blocks until the advisory lock is held (honours ctx).
// lost closes if the lock connection dies; release unlocks and returns the connection.
func (s *Store) AcquireSingleton(ctx context.Context) (release func(), lost <-chan struct{}, err error) {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("store: singleton acquire conn: %w", err)
	}
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, singletonLockID); err != nil {
		conn.Release()
		return nil, nil, fmt.Errorf("store: singleton lock: %w", err)
	}

	lostCh := make(chan struct{})
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(10 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				if err := conn.Ping(context.Background()); err != nil {
					close(lostCh)
					return
				}
			}
		}
	}()

	var once sync.Once
	release = func() {
		once.Do(func() {
			close(stop)
			<-done
			// If the conn was lost, the server already dropped the lock with the session.
			select {
			case <-lostCh:
			default:
				_, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock($1)`, singletonLockID)
			}
			conn.Release()
		})
	}
	return release, lostCh, nil
}
