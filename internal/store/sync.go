package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

type SyncInput struct {
	Since    int64
	Username string
	Studies  []Study
	Progress []CardProgress
	Resets   []ScopeReset
	Stats    *UserStats
}

type Snapshot struct {
	Seq      int64          `json:"seq"`
	Epoch    string         `json:"epoch"`
	Studies  []Study        `json:"studies"`
	Progress []CardProgress `json:"progress"`
	Resets   []ScopeReset   `json:"resets"`
	Stats    *UserStats     `json:"stats,omitempty"`
}

// Sync ensures the user row exists and applies one batch. It returns changes
// since input.Since, or a full snapshot when a push loses, plus all current
// scope resets and stats. Only study/progress batches advance the sequence cursor;
// resets and stats are always included in full and never move it on their own.
func (s *Store) Sync(ctx context.Context, userID string, input SyncInput) (Snapshot, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Snapshot{}, err
	}
	defer tx.Rollback()

	nowMs := time.Now().UnixMilli()
	// Stateless HMAC sessions survive a recreated SQLite file. Recreate only the
	// missing user row (never touching token_enc) before reading or bumping seq.
	username := input.Username
	if username == "" {
		username = userID
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO users (lichess_id, username, seq, created_at)
VALUES (?, ?, 0, ?)
ON CONFLICT (lichess_id) DO NOTHING
`, userID, username, nowMs); err != nil {
		return Snapshot{}, fmt.Errorf("ensure user: %w", err)
	}

	var batchSeq int64
	if err := tx.QueryRowContext(ctx, `SELECT seq FROM users WHERE lichess_id = ?`, userID).Scan(&batchSeq); err != nil {
		return Snapshot{}, fmt.Errorf("read seq: %w", err)
	}
	if len(input.Studies) > 0 || len(input.Progress) > 0 {
		if err := tx.QueryRowContext(ctx,
			`UPDATE users SET seq = seq + 1 WHERE lichess_id = ? RETURNING seq`, userID).Scan(&batchSeq); err != nil {
			return Snapshot{}, fmt.Errorf("advance seq: %w", err)
		}
	}

	hasConflict := false
	for _, study := range input.Studies {
		if study.UpdatedAt == 0 {
			study.UpdatedAt = nowMs
		}
		if study.Color == "" {
			study.Color = "white"
		}
		result, err := tx.ExecContext(ctx, upsertStudySQL,
			userID, study.StudyID, study.Title, study.Color, study.Deleted, study.UpdatedAt, batchSeq)
		if err != nil {
			return Snapshot{}, fmt.Errorf("upsert study %s: %w", study.StudyID, err)
		}
		won, err := result.RowsAffected()
		if err != nil {
			return Snapshot{}, err
		}
		if won == 0 {
			hasConflict = true
			continue
		}
		if study.Deleted {
			prefix := study.StudyID + ":"
			if _, err := tx.ExecContext(ctx, upsertResetSQL, userID, prefix, study.UpdatedAt); err != nil {
				return Snapshot{}, fmt.Errorf("reset progress for deleted study %s: %w", study.StudyID, err)
			}
		}
	}

	for _, reset := range input.Resets {
		if _, err := tx.ExecContext(ctx, upsertResetSQL, userID, reset.Prefix, reset.ResetAt); err != nil {
			return Snapshot{}, fmt.Errorf("upsert reset %s: %w", reset.Prefix, err)
		}
	}

	resets, err := readResets(ctx, tx, userID)
	if err != nil {
		return Snapshot{}, err
	}

	for _, card := range input.Progress {
		// Watermarks beat any write at or before resetAt, including cards the
		// server has never stored. Rejected cards are not written to SQLite.
		if resetAt, ok := coveringReset(resets, card.CardKey); ok && card.ReviewedAt <= resetAt {
			hasConflict = true
			continue
		}
		result, err := tx.ExecContext(ctx, upsertProgressSQL,
			userID, card.CardKey, card.DueAt, card.Interval, card.Reviews, card.Lapses, card.ReviewedAt, card.Deleted, batchSeq)
		if err != nil {
			return Snapshot{}, fmt.Errorf("upsert progress %s: %w", card.CardKey, err)
		}
		won, err := result.RowsAffected()
		if err != nil {
			return Snapshot{}, err
		}
		if won == 0 {
			hasConflict = true
		}
	}

	if input.Stats != nil {
		if _, err := tx.ExecContext(ctx, upsertStatsSQL,
			userID, input.Stats.TotalPoints, input.Stats.StreakDays, input.Stats.LastDay, input.Stats.UpdatedAt); err != nil {
			return Snapshot{}, fmt.Errorf("upsert stats: %w", err)
		}
	}

	since := min(input.Since, batchSeq)
	if hasConflict {
		// Conflicts are rare. A full snapshot includes every winning row without
		// separate per-key queries and duplicate-prone merge logic.
		since = 0
	}
	snapshot, err := readSnapshot(ctx, tx, userID, since, resets)
	if err != nil {
		return Snapshot{}, err
	}
	snapshot.Seq = batchSeq
	snapshot.Epoch = s.epoch

	if err := tx.Commit(); err != nil {
		return Snapshot{}, err
	}
	return snapshot, nil
}

func coveringReset(resets []ScopeReset, cardKey string) (int64, bool) {
	var maxReset int64
	found := false
	for _, reset := range resets {
		if strings.HasPrefix(cardKey, reset.Prefix) && (!found || reset.ResetAt > maxReset) {
			maxReset = reset.ResetAt
			found = true
		}
	}
	return maxReset, found
}

func withoutResetCards(cards []CardProgress, resets []ScopeReset) []CardProgress {
	if len(resets) == 0 || len(cards) == 0 {
		return cards
	}
	kept := make([]CardProgress, 0, len(cards))
	for _, card := range cards {
		if resetAt, ok := coveringReset(resets, card.CardKey); ok && card.ReviewedAt <= resetAt {
			continue
		}
		kept = append(kept, card)
	}
	return kept
}

func readSnapshot(ctx context.Context, tx *sql.Tx, userID string, since int64, resets []ScopeReset) (Snapshot, error) {
	studies, err := readStudies(ctx, tx, userID, since)
	if err != nil {
		return Snapshot{}, err
	}
	progress, err := readProgress(ctx, tx, userID, since)
	if err != nil {
		return Snapshot{}, err
	}
	stats, err := readStats(ctx, tx, userID)
	if err != nil {
		return Snapshot{}, err
	}

	return Snapshot{
		Studies:  studies,
		Progress: withoutResetCards(progress, resets),
		Resets:   resets,
		Stats:    stats,
	}, nil
}

func readStats(ctx context.Context, tx *sql.Tx, userID string) (*UserStats, error) {
	var stats UserStats
	err := tx.QueryRowContext(ctx, `
SELECT total_points, streak_days, last_day, updated_at
FROM user_stats
WHERE lichess_id = ?
`, userID).Scan(&stats.TotalPoints, &stats.StreakDays, &stats.LastDay, &stats.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read stats: %w", err)
	}
	return &stats, nil
}

func readStudies(ctx context.Context, tx *sql.Tx, userID string, since int64) ([]Study, error) {
	rows, err := tx.QueryContext(ctx, `
SELECT study_id, title, color, deleted, updated_at
FROM user_studies
WHERE lichess_id = ? AND seq > ?
ORDER BY seq, study_id
`, userID, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	studies := make([]Study, 0)
	for rows.Next() {
		study, err := scanStudy(rows)
		if err != nil {
			return nil, err
		}
		studies = append(studies, study)
	}
	return studies, rows.Err()
}

func readResets(ctx context.Context, tx *sql.Tx, userID string) ([]ScopeReset, error) {
	rows, err := tx.QueryContext(ctx, `
SELECT scope_prefix, reset_at FROM scope_resets WHERE lichess_id = ? ORDER BY scope_prefix
`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	resets := make([]ScopeReset, 0)
	for rows.Next() {
		var reset ScopeReset
		if err := rows.Scan(&reset.Prefix, &reset.ResetAt); err != nil {
			return nil, err
		}
		resets = append(resets, reset)
	}
	return resets, rows.Err()
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanStudy(row rowScanner) (Study, error) {
	var study Study
	err := row.Scan(&study.StudyID, &study.Title, &study.Color, &study.Deleted, &study.UpdatedAt)
	return study, err
}

func readProgress(ctx context.Context, tx *sql.Tx, userID string, since int64) ([]CardProgress, error) {
	rows, err := tx.QueryContext(ctx, `
SELECT card_key, due_at, interval, reviews, lapses, reviewed_at, deleted
FROM card_progress
WHERE lichess_id = ? AND seq > ?
ORDER BY seq, card_key
`, userID, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	progress := make([]CardProgress, 0)
	for rows.Next() {
		card, err := scanCard(rows)
		if err != nil {
			return nil, err
		}
		progress = append(progress, card)
	}
	return progress, rows.Err()
}

func scanCard(row rowScanner) (CardProgress, error) {
	var card CardProgress
	err := row.Scan(&card.CardKey, &card.DueAt, &card.Interval, &card.Reviews, &card.Lapses, &card.ReviewedAt, &card.Deleted)
	return card, err
}
