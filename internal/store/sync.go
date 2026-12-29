package store

import (
	"context"
	"database/sql"
	"fmt"
)

type SyncInput struct {
	Since    int64
	Studies  []Study
	Progress []CardProgress
	Stats    *UserStats
}

type Snapshot struct {
	Seq      int64          `json:"seq"`
	Studies  []Study        `json:"studies"`
	Progress []CardProgress `json:"progress"`
	Stats    *UserStats     `json:"stats,omitempty"`
}

// Changes returns every row changed after cursor since, plus the user's
// current high-water mark. An empty Since (0) returns the full state.
func (s *Store) Changes(ctx context.Context, userID string, since int64) (Snapshot, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Snapshot{}, err
	}
	defer tx.Rollback()

	snapshot, err := readSnapshot(ctx, tx, userID, since)
	if err != nil {
		return Snapshot{}, err
	}
	if err := tx.Commit(); err != nil {
		return Snapshot{}, err
	}

	return snapshot, nil
}

// Sync applies one batch of client changes and returns all changes (both this
// batch's winning rows and anything other devices wrote since input.Since).
// Each batch advances the user's monotonic sequence counter by one.
func (s *Store) Sync(ctx context.Context, userID string, input SyncInput) (Snapshot, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Snapshot{}, err
	}
	defer tx.Rollback()

	var batchSeq int64
	err = tx.QueryRowContext(ctx,
		`UPDATE users SET seq = seq + 1 WHERE lichess_id = ? RETURNING seq`, userID).Scan(&batchSeq)
	if err != nil {
		return Snapshot{}, fmt.Errorf("advance seq: %w", err)
	}

	for _, study := range input.Studies {
		_, err := tx.StmtContext(ctx, s.upsertStudy).ExecContext(ctx,
			userID, study.StudyID, study.Title, study.Color, study.ChapterID, study.Deleted, batchSeq)
		if err != nil {
			return Snapshot{}, fmt.Errorf("upsert study %s: %w", study.StudyID, err)
		}
	}

	for _, card := range input.Progress {
		_, err := tx.StmtContext(ctx, s.upsertProgress).ExecContext(ctx,
			userID, card.CardKey, card.DueAt, card.Interval, card.Reviews, card.Lapses, card.ReviewedAt, batchSeq)
		if err != nil {
			return Snapshot{}, fmt.Errorf("upsert progress %s: %w", card.CardKey, err)
		}
	}

	if input.Stats != nil {
		if _, err := tx.StmtContext(ctx, s.upsertStats).ExecContext(ctx,
			userID, input.Stats.TotalPoints, input.Stats.StreakDays, input.Stats.LastDay, input.Stats.UpdatedAt, batchSeq); err != nil {
			return Snapshot{}, fmt.Errorf("upsert stats: %w", err)
		}
	}

	// Never ask for rows after the batch we just committed, even if the client
	// sent a bogus future cursor (e.g. after a server database restore).
	since := min(input.Since, batchSeq-1)
	snapshot, err := readSnapshot(ctx, tx, userID, since)
	if err != nil {
		return Snapshot{}, err
	}
	snapshot.Seq = batchSeq

	if err := tx.Commit(); err != nil {
		return Snapshot{}, err
	}

	return snapshot, nil
}

func readSnapshot(ctx context.Context, tx *sql.Tx, userID string, since int64) (Snapshot, error) {
	var seq int64
	err := tx.QueryRowContext(ctx, `SELECT seq FROM users WHERE lichess_id = ?`, userID).Scan(&seq)
	if err != nil {
		return Snapshot{}, fmt.Errorf("read seq: %w", err)
	}

	studies, err := readStudies(ctx, tx, userID, since)
	if err != nil {
		return Snapshot{}, err
	}
	progress, err := readProgress(ctx, tx, userID, since)
	if err != nil {
		return Snapshot{}, err
	}

	stats, err := readStats(ctx, tx, userID, since)
	if err != nil {
		return Snapshot{}, err
	}

	return Snapshot{Seq: seq, Studies: studies, Progress: progress, Stats: stats}, nil
}

func readStats(ctx context.Context, tx *sql.Tx, userID string, since int64) (*UserStats, error) {
	var stats UserStats
	err := tx.QueryRowContext(ctx, `
SELECT total_points, streak_days, last_day, updated_at
FROM user_stats
WHERE lichess_id = ? AND seq > ?
`, userID, since).Scan(&stats.TotalPoints, &stats.StreakDays, &stats.LastDay, &stats.UpdatedAt)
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
SELECT study_id, title, color, chapter_id, deleted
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
		var study Study
		if err := rows.Scan(&study.StudyID, &study.Title, &study.Color, &study.ChapterID, &study.Deleted); err != nil {
			return nil, err
		}
		studies = append(studies, study)
	}

	return studies, rows.Err()
}

func readProgress(ctx context.Context, tx *sql.Tx, userID string, since int64) ([]CardProgress, error) {
	rows, err := tx.QueryContext(ctx, `
SELECT card_key, due_at, interval, reviews, lapses, reviewed_at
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
		var card CardProgress
		if err := rows.Scan(&card.CardKey, &card.DueAt, &card.Interval, &card.Reviews, &card.Lapses, &card.ReviewedAt); err != nil {
			return nil, err
		}
		progress = append(progress, card)
	}

	return progress, rows.Err()
}
