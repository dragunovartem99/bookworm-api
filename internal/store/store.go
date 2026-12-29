// Package store keeps users, encrypted Lichess tokens, study lists and card
// progress in SQLite. Study PGNs and move trees are never stored here: clients
// fetch them from Lichess directly.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

var ErrNotFound = errors.New("not found")

type User struct {
	LichessID string
	Username  string
	TokenEnc  []byte
}

type Study struct {
	StudyID   string `json:"studyId"`
	Title     string `json:"title"`
	Color     string `json:"color"`
	Deleted   bool   `json:"deleted"`
	UpdatedAt int64  `json:"updatedAt"`
}

type ScopeReset struct {
	Prefix  string `json:"prefix"`
	ResetAt int64  `json:"resetAt"`
}

type CardProgress struct {
	CardKey    string `json:"cardKey"`
	DueAt      int64  `json:"dueAt"`
	Interval   int64  `json:"interval"`
	Reviews    int64  `json:"reviews"`
	Lapses     int64  `json:"lapses"`
	ReviewedAt int64  `json:"reviewedAt"`
	Deleted    bool   `json:"deleted"`
}

type UserStats struct {
	TotalPoints int64  `json:"totalPoints"`
	StreakDays  int64  `json:"streakDays"`
	LastDay     string `json:"lastDay"`
	UpdatedAt   int64  `json:"updatedAt"`
}

type Store struct {
	db             *sql.DB
	epoch          string
	upsertStudy    *sql.Stmt
	upsertProgress *sql.Stmt
	upsertStats    *sql.Stmt
}

// Open opens (or creates) the SQLite database, migrates its schema and prepares
// statements.
func Open(path string) (*Store, error) {
	dsn := "file:" + path + "?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_txlock=immediate"

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// WAL allows concurrent readers, while IMMEDIATE transactions serialize
	// writers up front instead of deadlocking on lock upgrade.
	db.SetMaxOpenConns(4)

	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("apply migrations: %w", err)
	}
	epoch, err := ensureEpoch(db)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("ensure epoch: %w", err)
	}

	upsertStudy, err := db.Prepare(upsertStudySQL)
	if err != nil {
		db.Close()
		return nil, err
	}
	upsertProgress, err := db.Prepare(upsertProgressSQL)
	if err != nil {
		db.Close()
		return nil, err
	}
	upsertStats, err := db.Prepare(upsertStatsSQL)
	if err != nil {
		db.Close()
		return nil, err
	}

	return &Store{
		db: db, epoch: epoch, upsertStudy: upsertStudy, upsertProgress: upsertProgress, upsertStats: upsertStats,
	}, nil
}

func migrate(db *sql.DB) error {
	var version int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}

	for version < len(migrations) {
		next := version + 1
		tx, err := db.BeginTx(context.Background(), nil)
		if err != nil {
			return err
		}
		for _, statement := range migrations[version] {
			if _, err := tx.Exec(statement); err != nil {
				tx.Rollback()
				return fmt.Errorf("migration %d: %w", next, err)
			}
		}
		if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, next)); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d version: %w", next, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("migration %d commit: %w", next, err)
		}
		version = next
	}

	return nil
}

func (s *Store) Close() error {
	s.upsertStudy.Close()
	s.upsertProgress.Close()
	s.upsertStats.Close()
	return s.db.Close()
}

// UpsertUser saves the user profile and its encrypted Lichess token on first
// sign-in or token replacement, preserving the sync sequence counter.
func (s *Store) UpsertUser(ctx context.Context, u User) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO users (lichess_id, username, token_enc, seq, created_at)
VALUES (?, ?, ?, 0, ?)
ON CONFLICT (lichess_id) DO UPDATE SET
	username  = excluded.username,
	token_enc = excluded.token_enc
`, u.LichessID, u.Username, u.TokenEnc, time.Now().UnixMilli())

	return err
}

func (s *Store) Token(ctx context.Context, lichessID string) ([]byte, error) {
	var data []byte
	err := s.db.QueryRowContext(ctx, `SELECT token_enc FROM users WHERE lichess_id = ?`, lichessID).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && len(data) == 0) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	return data, nil
}

func (s *Store) DeleteToken(ctx context.Context, lichessID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET token_enc = NULL WHERE lichess_id = ?`, lichessID)
	return err
}
