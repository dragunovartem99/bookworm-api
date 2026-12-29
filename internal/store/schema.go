package store

const schema = `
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
	chapter_id TEXT    NOT NULL DEFAULT '',
	deleted    INTEGER NOT NULL DEFAULT 0,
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
	seq         INTEGER NOT NULL,
	PRIMARY KEY (lichess_id, card_key)
);
CREATE INDEX IF NOT EXISTS card_progress_seq ON card_progress (lichess_id, seq);
`

const upsertStudySQL = `
INSERT INTO user_studies (lichess_id, study_id, title, color, chapter_id, deleted, seq)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (lichess_id, study_id) DO UPDATE SET
	title      = excluded.title,
	color      = excluded.color,
	chapter_id = excluded.chapter_id,
	deleted    = excluded.deleted,
	seq        = excluded.seq
`

// Per-card last-write-wins by reviewed_at: a stale write leaves both the
// progress row and its seq untouched, so it is never broadcast as new.
const upsertProgressSQL = `
INSERT INTO card_progress (lichess_id, card_key, due_at, interval, reviews, lapses, reviewed_at, seq)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (lichess_id, card_key) DO UPDATE SET
	due_at      = excluded.due_at,
	interval    = excluded.interval,
	reviews     = excluded.reviews,
	lapses      = excluded.lapses,
	reviewed_at = excluded.reviewed_at,
	seq         = excluded.seq
WHERE excluded.reviewed_at >= card_progress.reviewed_at
`
