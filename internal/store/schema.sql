-- The schema of the flakefleet store. Every statement must be safe to run again.
-- Names are unqualified, so the tables live in the first schema of search_path.

CREATE TABLE IF NOT EXISTS runs (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    binary_path  text        NOT NULL,
    binary_hash  text        NOT NULL,
    rerun_budget integer     NOT NULL,
    created      timestamptz NOT NULL
);

ALTER TABLE runs ADD COLUMN IF NOT EXISTS trace_parent text NOT NULL DEFAULT '';

-- Shards are claimed in id order, which is creation order.
CREATE TABLE IF NOT EXISTS shards (
    id        bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    run_id    bigint  NOT NULL REFERENCES runs (id) ON DELETE CASCADE,
    -- The fencing number. Every claim raises it.
    attempt   bigint  NOT NULL DEFAULT 0,
    held      boolean NOT NULL DEFAULT false,
    -- Not held and has a QUEUED test. Kept here so that a claim locks and
    -- rechecks a single row.
    claimable boolean NOT NULL DEFAULT true,
    -- When the lease ends. Only meaningful while held.
    expires   timestamptz,
    CHECK (NOT (held AND claimable)),
    CHECK (NOT held OR expires IS NOT NULL)
);

-- How many of the shard's leases have expired. At core.MaxExpiries the shard is
-- given up.
ALTER TABLE shards ADD COLUMN IF NOT EXISTS expiries integer NOT NULL DEFAULT 0;

CREATE INDEX IF NOT EXISTS shards_claimable ON shards (id) WHERE claimable;
CREATE INDEX IF NOT EXISTS shards_held ON shards (expires) WHERE held;
-- An abort locks every shard of a run.
CREATE INDEX IF NOT EXISTS shards_by_run ON shards (run_id, id);

CREATE TABLE IF NOT EXISTS tests (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    run_id     bigint NOT NULL REFERENCES runs (id) ON DELETE CASCADE,
    shard_id   bigint NOT NULL REFERENCES shards (id) ON DELETE CASCADE,
    name       text   NOT NULL,
    timeout_ns bigint NOT NULL,
    env        jsonb,
    state      text   NOT NULL DEFAULT 'QUEUED'
        CHECK (state IN ('QUEUED', 'LEASED', 'PASSED', 'FAILED', 'FLAKY', 'TIMED_OUT')),
    -- Who holds or last held the test. Empty before the first claim.
    worker     text   NOT NULL DEFAULT ''
);

-- Whether the pass was taken from the cache when the run was created.
ALTER TABLE tests ADD COLUMN IF NOT EXISTS cached boolean NOT NULL DEFAULT false;

CREATE INDEX IF NOT EXISTS tests_by_shard ON tests (shard_id, id);
CREATE INDEX IF NOT EXISTS tests_by_run ON tests (run_id, id);

-- One row per recorded execution. The unique constraint is what makes a test
-- have at most one result per lease.
CREATE TABLE IF NOT EXISTS executions (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    test_id     bigint      NOT NULL REFERENCES tests (id) ON DELETE CASCADE,
    run_id      bigint      NOT NULL REFERENCES runs (id) ON DELETE CASCADE,
    binary_hash text        NOT NULL,
    test_name   text        NOT NULL,
    attempt     bigint      NOT NULL,
    worker      text        NOT NULL,
    outcome     text        NOT NULL,
    duration_ns bigint      NOT NULL,
    output      bytea,
    recorded_at timestamptz NOT NULL,
    UNIQUE (test_id, attempt)
);

CREATE INDEX IF NOT EXISTS executions_history ON executions (binary_hash, test_name, id);

-- One row per core.CacheKey that has a clean pass and no failure or timeout
-- recorded since. A row is only written while holding the history lock of its
-- binary hash and test name.
CREATE TABLE IF NOT EXISTS result_cache (
    key text PRIMARY KEY
);
