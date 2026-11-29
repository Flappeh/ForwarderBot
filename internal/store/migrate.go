package store

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// migrateLockID serialises concurrent replicas running CREATE TABLE at startup.
const migrateLockID = 727275

const schemaSQL = `
CREATE TABLE IF NOT EXISTS kv (
	key text PRIMARY KEY,
	val bytea NOT NULL
);
CREATE TABLE IF NOT EXISTS sources (
	id bigint PRIMARY KEY,
	access_hash bigint NOT NULL,
	title text NOT NULL,
	last_msg_id int NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS targets (
	id bigint PRIMARY KEY,
	title text NOT NULL,
	type text NOT NULL
);
CREATE TABLE IF NOT EXISTS routes (
	source_id bigint REFERENCES sources ON DELETE CASCADE,
	target_id bigint REFERENCES targets ON DELETE CASCADE,
	allow text[] NOT NULL DEFAULT '{}',
	block text[] NOT NULL DEFAULT '{}',
	paused bool NOT NULL DEFAULT false,
	PRIMARY KEY (source_id, target_id)
);
`

func (s *Store) migrate(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, migrateLockID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, schemaSQL)
		return err
	})
}
