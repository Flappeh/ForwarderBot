package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/flappeh/forwarderbot/internal/model"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var _ model.Store = (*Store)(nil)

// Store is the Postgres-backed model.Store.
type Store struct {
	pool *pgxpool.Pool
}

// New connects, pings and runs migrations.
func New(ctx context.Context, url string) (*Store, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("store: connect: %w", err)
	}
	s := &Store{pool: pool}
	if err := s.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("store: ping: %w", err)
	}
	if err := s.migrate(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("store: migrate: %w", err)
	}
	return s, nil
}

// Close releases the pool.
func (s *Store) Close() { s.pool.Close() }

func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

func (s *Store) GetKV(ctx context.Context, key string) ([]byte, bool, error) {
	var val []byte
	err := s.pool.QueryRow(ctx, `SELECT val FROM kv WHERE key = $1`, key).Scan(&val)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("store: get kv %q: %w", key, err)
	}
	return val, true, nil
}

func (s *Store) SetKV(ctx context.Context, key string, val []byte) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO kv (key, val) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET val = EXCLUDED.val`, key, val)
	if err != nil {
		return fmt.Errorf("store: set kv %q: %w", key, err)
	}
	return nil
}

func (s *Store) ListSources(ctx context.Context) ([]model.Source, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, access_hash, title, last_msg_id FROM sources ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("store: list sources: %w", err)
	}
	defer rows.Close()
	var out []model.Source
	for rows.Next() {
		var x model.Source
		if err := rows.Scan(&x.ID, &x.AccessHash, &x.Title, &x.LastMsgID); err != nil {
			return nil, fmt.Errorf("store: scan source: %w", err)
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *Store) GetSource(ctx context.Context, id int64) (model.Source, bool, error) {
	var x model.Source
	err := s.pool.QueryRow(ctx, `SELECT id, access_hash, title, last_msg_id FROM sources WHERE id = $1`, id).
		Scan(&x.ID, &x.AccessHash, &x.Title, &x.LastMsgID)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Source{}, false, nil
	}
	if err != nil {
		return model.Source{}, false, fmt.Errorf("store: get source %d: %w", id, err)
	}
	return x, true, nil
}

func (s *Store) UpsertSource(ctx context.Context, x model.Source) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO sources (id, access_hash, title, last_msg_id) VALUES ($1, $2, $3, $4)
		ON CONFLICT (id) DO UPDATE SET access_hash = EXCLUDED.access_hash, title = EXCLUDED.title, last_msg_id = EXCLUDED.last_msg_id`,
		x.ID, x.AccessHash, x.Title, x.LastMsgID)
	if err != nil {
		return fmt.Errorf("store: upsert source %d: %w", x.ID, err)
	}
	return nil
}

func (s *Store) SetLastMsgID(ctx context.Context, id int64, last int) error {
	_, err := s.pool.Exec(ctx, `UPDATE sources SET last_msg_id = $2 WHERE id = $1`, id, last)
	if err != nil {
		return fmt.Errorf("store: set last msg id %d: %w", id, err)
	}
	return nil
}

func (s *Store) DeleteSource(ctx context.Context, id int64) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM sources WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("store: delete source %d: %w", id, err)
	}
	return nil
}

func (s *Store) ListTargets(ctx context.Context) ([]model.Target, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, title, type FROM targets ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("store: list targets: %w", err)
	}
	defer rows.Close()
	var out []model.Target
	for rows.Next() {
		var x model.Target
		if err := rows.Scan(&x.ID, &x.Title, &x.Type); err != nil {
			return nil, fmt.Errorf("store: scan target: %w", err)
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *Store) GetTarget(ctx context.Context, id int64) (model.Target, bool, error) {
	var x model.Target
	err := s.pool.QueryRow(ctx, `SELECT id, title, type FROM targets WHERE id = $1`, id).
		Scan(&x.ID, &x.Title, &x.Type)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Target{}, false, nil
	}
	if err != nil {
		return model.Target{}, false, fmt.Errorf("store: get target %d: %w", id, err)
	}
	return x, true, nil
}

func (s *Store) UpsertTarget(ctx context.Context, x model.Target) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO targets (id, title, type) VALUES ($1, $2, $3)
		ON CONFLICT (id) DO UPDATE SET title = EXCLUDED.title, type = EXCLUDED.type`, x.ID, x.Title, x.Type)
	if err != nil {
		return fmt.Errorf("store: upsert target %d: %w", x.ID, err)
	}
	return nil
}

func (s *Store) DeleteTarget(ctx context.Context, id int64) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM targets WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("store: delete target %d: %w", id, err)
	}
	return nil
}

// MigrateTarget moves oldID to newID (chat migrated to supergroup). Routes that
// already exist for newID win over the old ones.
func (s *Store) MigrateTarget(ctx context.Context, oldID, newID int64) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO targets (id, title, type)
			SELECT $2, title, type FROM targets WHERE id = $1
			ON CONFLICT (id) DO UPDATE SET title = EXCLUDED.title, type = EXCLUDED.type`, oldID, newID); err != nil {
			return fmt.Errorf("store: migrate target copy: %w", err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM routes r WHERE r.target_id = $1
			AND EXISTS (SELECT 1 FROM routes x WHERE x.source_id = r.source_id AND x.target_id = $2)`, oldID, newID); err != nil {
			return fmt.Errorf("store: migrate target drop dup routes: %w", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE routes SET target_id = $2 WHERE target_id = $1`, oldID, newID); err != nil {
			return fmt.Errorf("store: migrate target move routes: %w", err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM targets WHERE id = $1`, oldID); err != nil {
			return fmt.Errorf("store: migrate target delete old: %w", err)
		}
		return nil
	})
}

const routeCols = `source_id, target_id, allow, block, paused`

func (s *Store) ListRoutes(ctx context.Context) ([]model.Route, error) {
	return s.queryRoutes(ctx, `SELECT `+routeCols+` FROM routes ORDER BY source_id, target_id`)
}

func (s *Store) RoutesForSource(ctx context.Context, sourceID int64) ([]model.Route, error) {
	return s.queryRoutes(ctx, `SELECT `+routeCols+` FROM routes WHERE source_id = $1 ORDER BY target_id`, sourceID)
}

func (s *Store) queryRoutes(ctx context.Context, sql string, args ...any) ([]model.Route, error) {
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("store: query routes: %w", err)
	}
	defer rows.Close()
	var out []model.Route
	for rows.Next() {
		var r model.Route
		if err := rows.Scan(&r.SourceID, &r.TargetID, &r.Allow, &r.Block, &r.Paused); err != nil {
			return nil, fmt.Errorf("store: scan route: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) GetRoute(ctx context.Context, sourceID, targetID int64) (model.Route, bool, error) {
	var r model.Route
	err := s.pool.QueryRow(ctx, `SELECT `+routeCols+` FROM routes WHERE source_id = $1 AND target_id = $2`,
		sourceID, targetID).Scan(&r.SourceID, &r.TargetID, &r.Allow, &r.Block, &r.Paused)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Route{}, false, nil
	}
	if err != nil {
		return model.Route{}, false, fmt.Errorf("store: get route: %w", err)
	}
	return r, true, nil
}

func (s *Store) UpsertRoute(ctx context.Context, r model.Route) error {
	// nil slices would violate NOT NULL; store empty arrays instead.
	if r.Allow == nil {
		r.Allow = []string{}
	}
	if r.Block == nil {
		r.Block = []string{}
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO routes (source_id, target_id, allow, block, paused) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (source_id, target_id) DO UPDATE SET allow = EXCLUDED.allow, block = EXCLUDED.block, paused = EXCLUDED.paused`,
		r.SourceID, r.TargetID, r.Allow, r.Block, r.Paused)
	if err != nil {
		return fmt.Errorf("store: upsert route: %w", err)
	}
	return nil
}

func (s *Store) DeleteRoute(ctx context.Context, sourceID, targetID int64) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM routes WHERE source_id = $1 AND target_id = $2`, sourceID, targetID)
	if err != nil {
		return fmt.Errorf("store: delete route: %w", err)
	}
	return nil
}
