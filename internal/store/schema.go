package store

const schemaV1 = `
CREATE TABLE IF NOT EXISTS users (
	lichess_id TEXT PRIMARY KEY,
	username   TEXT    NOT NULL,
	token_enc  BLOB,
	seq        INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS user_studies (
	lichess_id TEXT    NOT NULL REFERENCES users (lichess_id) ON DELETE CASCADE,
	study_id   TEXT    NOT NULL,
	title      TEXT    NOT NULL DEFAULT '',
	color      TEXT    NOT NULL DEFAULT 'white',
	deleted    INTEGER NOT NULL DEFAULT 0,
	updated_at INTEGER NOT NULL DEFAULT 0,
	seq        INTEGER NOT NULL,
	PRIMARY KEY (lichess_id, study_id)
);
CREATE INDEX IF NOT EXISTS user_studies_seq ON user_studies (lichess_id, seq);

CREATE TABLE IF NOT EXISTS card_progress (
	lichess_id  TEXT    NOT NULL REFERENCES users (lichess_id) ON DELETE CASCADE,
	card_key    TEXT    NOT NULL,
	due_at      INTEGER NOT NULL,
	interval    INTEGER NOT NULL,
	reviews     INTEGER NOT NULL,
	lapses      INTEGER NOT NULL,
	reviewed_at INTEGER NOT NULL,
	deleted     INTEGER NOT NULL DEFAULT 0,
	seq         INTEGER NOT NULL,
	PRIMARY KEY (lichess_id, card_key)
);
CREATE INDEX IF NOT EXISTS card_progress_seq ON card_progress (lichess_id, seq);

CREATE TABLE IF NOT EXISTS user_stats (
	lichess_id   TEXT PRIMARY KEY REFERENCES users (lichess_id) ON DELETE CASCADE,
	total_points INTEGER NOT NULL DEFAULT 0,
	streak_days  INTEGER NOT NULL DEFAULT 0,
	last_day     TEXT NOT NULL DEFAULT '',
	updated_at   INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS scope_resets (
	lichess_id   TEXT    NOT NULL REFERENCES users (lichess_id) ON DELETE CASCADE,
	scope_prefix TEXT    NOT NULL,
	reset_at     INTEGER NOT NULL,
	PRIMARY KEY (lichess_id, scope_prefix)
);

CREATE TABLE IF NOT EXISTS app_meta (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
`

const upsertStudySQL = `
INSERT INTO user_studies (lichess_id, study_id, title, color, deleted, updated_at, seq)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (lichess_id, study_id) DO UPDATE SET
	title      = excluded.title,
	color      = excluded.color,
	deleted    = excluded.deleted,
	updated_at = excluded.updated_at,
	seq        = excluded.seq
WHERE excluded.updated_at >= user_studies.updated_at
`

const upsertResetSQL = `
INSERT INTO scope_resets (lichess_id, scope_prefix, reset_at)
VALUES (?, ?, ?)
ON CONFLICT (lichess_id, scope_prefix) DO UPDATE SET
	reset_at = excluded.reset_at
WHERE excluded.reset_at >= scope_resets.reset_at
`

// Per-card last-write-wins by reviewed_at: a stale write leaves both the
// progress row and its seq untouched. Tombstones (deleted = 1) use reviewed_at
// as their deletion timestamp. Scope resets are pure watermarks in scope_resets
// and never fan out per-card tombstones.
const upsertProgressSQL = `
INSERT INTO card_progress (lichess_id, card_key, due_at, interval, reviews, lapses, reviewed_at, deleted, seq)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (lichess_id, card_key) DO UPDATE SET
	due_at      = excluded.due_at,
	interval    = excluded.interval,
	reviews     = excluded.reviews,
	lapses      = excluded.lapses,
	reviewed_at = excluded.reviewed_at,
	deleted     = excluded.deleted,
	seq         = excluded.seq
WHERE excluded.reviewed_at >= card_progress.reviewed_at
`

const upsertStatsSQL = `
INSERT INTO user_stats (lichess_id, total_points, streak_days, last_day, updated_at)
VALUES (?, ?, ?, ?, ?)
ON CONFLICT (lichess_id) DO UPDATE SET
	total_points = excluded.total_points,
	streak_days  = excluded.streak_days,
	last_day     = excluded.last_day,
	updated_at   = excluded.updated_at
WHERE excluded.updated_at >= user_stats.updated_at
`
