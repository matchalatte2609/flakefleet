package store

import (
	"context"
	_ "embed"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/matchalatte2609/flakefleet/internal/core"
)

//go:embed schema.sql
var schema string

// The first keys of the advisory locks that this package takes. Advisory locks
// are shared by the whole database, so these keep the two uses apart.
const (
	lockMigrate int32 = 0x666c0001
	lockHistory int32 = 0x666c0002
)

// Migrate creates the tables and indexes that are missing. It is safe to run
// again, and from several processes at once. It only creates: a later change to
// a table that already exists needs its own statement in schema.sql.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	err := inTx(ctx, pool, func(tx pgx.Tx) error {
		// CREATE ... IF NOT EXISTS can still fail when two sessions race.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1::int, 0)`, lockMigrate); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, schema)
		return err
	})
	if err != nil {
		return fmt.Errorf("apply schema: %w", err)
	}
	return nil
}

// Store is a core.Store on PostgreSQL. It keeps no state of its own, so any
// number of them, before or after a restart, can share one database.
type Store struct {
	pool     *pgxpool.Pool
	clock    core.Clock
	detector core.Detector
}

var (
	_ core.Store   = (*Store)(nil)
	_ core.Aborter = (*Store)(nil)
)

// New returns a Store on a database that Migrate has been run on. The caller
// still owns the pool and closes it.
func New(pool *pgxpool.Pool, clock core.Clock, detector core.Detector) *Store {
	return &Store{pool: pool, clock: clock, detector: detector}
}

// inTx runs f in a transaction. The queries rely on READ COMMITTED, where each
// statement after a row lock sees what the previous holder committed, so it is
// set here rather than left to the server's default.
func inTx(ctx context.Context, pool *pgxpool.Pool, f func(pgx.Tx) error) error {
	return pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, f)
}

// dbTime cuts t to what timestamptz holds, so that a time returned to a caller
// equals the same time read back later.
func dbTime(t time.Time) time.Time {
	return t.UTC().Truncate(time.Microsecond)
}

func (s *Store) now() time.Time { return dbTime(s.clock.Now()) }

// parseID turns an identifier back into its row id. It reports false for
// anything this store could not have handed out.
func parseID[T ~string](id T) (int64, bool) {
	n, err := strconv.ParseInt(string(id), 10, 64)
	return n, err == nil && strconv.FormatInt(n, 10) == string(id)
}

func formatID[T ~string](n int64) T { return T(strconv.FormatInt(n, 10)) }
