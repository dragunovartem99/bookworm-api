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

// Changes returns rows changed after since and all current scope resets.
func (s *Store) Changes(ctx context.Context, userID string, since int64) (Snapshot, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Snapshot{}, err
	}
	defer tx.Rollback()

	snapshot, err := readSnapshot(ctx, tx, userID, since, since)
	if err != nil {
		return Snapshot{}, err
	}
	snapshot.Epoch = s.epoch
	if err := tx.Commit(); err != nil {
		return Snapshot{}, err
	}
	return snapshot, nil
}

// Sync ensures the user row exists, applies one batch and returns changes since
// input.Since plus server winners for losing pushes and all current scope resets.
func (s *Store) Sync(ctx context.Context, userID string, input SyncInput) (Snapshot, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Snapshot{}, err
	}
	defer tx.Rollback()

	nowMs := time.Now().UnixMilli()
	// Stateless HMAC sessions survive a recreated SQLite file. Recreate only the
	// missing user row (never touching token_enc) before reading or bumping seq.
	if _, err := tx.ExecContext(ctx, `
INSERT INTO users (lichess_id, username, seq, created_at)
VALUES (?, ?, 0, ?)
ON CONFLICT (lichess_id) DO NOTHING
`, userID, userID, nowMs); err != nil {
		return Snapshot{}, fmt.Errorf("ensure user: %w", err)
	}

	if len(input.Studies) == 0 && len(input.Progress) == 0 && len(input.Resets) == 0 && input.Stats == nil {
		var seq int64
		if err := tx.QueryRowContext(ctx, `SELECT seq FROM users WHERE lichess_id = ?`, userID).Scan(&seq); err != nil {
			return Snapshot{}, fmt.Errorf("read seq: %w", err)
		}
		snapshot, err := readSnapshot(ctx, tx, userID, min(input.Since, seq), 0)
		if err != nil {
			return Snapshot{}, err
		}
		snapshot.Epoch = s.epoch
		if err := tx.Commit(); err != nil {
			return Snapshot{}, err
		}
		return snapshot, nil
	}

	var batchSeq int64
	err = tx.QueryRowContext(ctx,
		`UPDATE users SET seq = seq + 1 WHERE lichess_id = ? RETURNING seq`, userID).Scan(&batchSeq)
	if err != nil {
		return Snapshot{}, fmt.Errorf("advance seq: %w", err)
	}

	losingStudyIDs := make([]string, 0)
	for _, study := range input.Studies {
		if study.UpdatedAt == 0 {
			study.UpdatedAt = nowMs
		}
		if study.Color == "" {
			study.Color = "white"
		}
		result, err := tx.StmtContext(ctx, s.upsertStudy).ExecContext(ctx,
			userID, study.StudyID, study.Title, study.Color, study.Deleted, study.UpdatedAt, batchSeq)
		if err != nil {
			return Snapshot{}, fmt.Errorf("upsert study %s: %w", study.StudyID, err)
		}
		won, err := result.RowsAffected()
		if err != nil {
			return Snapshot{}, err
		}
		if won == 0 {
			losingStudyIDs = append(losingStudyIDs, study.StudyID)
			continue
		}
		if study.Deleted {
			prefix := study.StudyID + ":"
			if _, err := tx.ExecContext(ctx, `
UPDATE card_progress SET deleted = 1, reviewed_at = MAX(reviewed_at, ?), seq = ?
WHERE lichess_id = ? AND substr(card_key, 1, ?) = ? AND deleted = 0
`, study.UpdatedAt, batchSeq, userID, len(prefix), prefix); err != nil {
				return Snapshot{}, fmt.Errorf("tombstone progress for study %s: %w", study.StudyID, err)
			}
		}
	}

	for _, reset := range input.Resets {
		result, err := tx.ExecContext(ctx, upsertResetSQL, userID, reset.Prefix, reset.ResetAt)
		if err != nil {
			return Snapshot{}, fmt.Errorf("upsert reset %s: %w", reset.Prefix, err)
		}
		won, err := result.RowsAffected()
		if err != nil {
			return Snapshot{}, err
		}
		if won == 0 {
			continue
		}
		// Tombstone existing older cards with the new seq so delta readers receive them.
		if _, err := tx.ExecContext(ctx, `
UPDATE card_progress SET deleted = 1, reviewed_at = ?, seq = ?
WHERE lichess_id = ? AND substr(card_key, 1, ?) = ? AND deleted = 0 AND reviewed_at <= ?
`, reset.ResetAt, batchSeq, userID, len(reset.Prefix), reset.Prefix, reset.ResetAt); err != nil {
			return Snapshot{}, fmt.Errorf("apply reset %s: %w", reset.Prefix, err)
		}
	}

	resets, err := readResets(ctx, tx, userID)
	if err != nil {
		return Snapshot{}, err
	}

	losingCardKeys := make([]string, 0)
	for _, card := range input.Progress {
		// An offline review older than a scope reset loses to that reset, even when
		// the server has never seen this card before. Post-reset reviews stay active.
		if !card.Deleted {
			if resetAt, ok := coveringReset(resets, card.CardKey); ok && resetAt >= card.ReviewedAt {
				card.Deleted = true
				card.ReviewedAt = resetAt
			}
		}
		result, err := tx.StmtContext(ctx, s.upsertProgress).ExecContext(ctx,
			userID, card.CardKey, card.DueAt, card.Interval, card.Reviews, card.Lapses, card.ReviewedAt, card.Deleted, batchSeq)
		if err != nil {
			return Snapshot{}, fmt.Errorf("upsert progress %s: %w", card.CardKey, err)
		}
		won, err := result.RowsAffected()
		if err != nil {
			return Snapshot{}, err
		}
		if won == 0 {
			losingCardKeys = append(losingCardKeys, card.CardKey)
		}
	}

	if input.Stats != nil {
		if _, err := tx.StmtContext(ctx, s.upsertStats).ExecContext(ctx,
			userID, input.Stats.TotalPoints, input.Stats.StreakDays, input.Stats.LastDay, input.Stats.UpdatedAt, batchSeq); err != nil {
			return Snapshot{}, fmt.Errorf("upsert stats: %w", err)
		}
	}

	since := min(input.Since, batchSeq-1)
	snapshot, err := readSnapshot(ctx, tx, userID, since, 0)
	if err != nil {
		return Snapshot{}, err
	}
	snapshot.Seq = batchSeq
	snapshot.Epoch = s.epoch

	if err := appendLosingStudies(ctx, tx, userID, losingStudyIDs, &snapshot); err != nil {
		return Snapshot{}, err
	}
	if err := appendLosingProgress(ctx, tx, userID, losingCardKeys, &snapshot); err != nil {
		return Snapshot{}, err
	}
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

func readSnapshot(ctx context.Context, tx *sql.Tx, userID string, since, statsSince int64) (Snapshot, error) {
	var seq int64
	if err := tx.QueryRowContext(ctx, `SELECT seq FROM users WHERE lichess_id = ?`, userID).Scan(&seq); err != nil {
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
	resets, err := readResets(ctx, tx, userID)
	if err != nil {
		return Snapshot{}, err
	}
	stats, err := readStats(ctx, tx, userID, statsSince)
	if err != nil {
		return Snapshot{}, err
	}

	return Snapshot{Seq: seq, Studies: studies, Progress: progress, Resets: resets, Stats: stats}, nil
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

func appendLosingStudies(ctx context.Context, tx *sql.Tx, userID string, ids []string, snapshot *Snapshot) error {
	seen := make(map[string]bool, len(snapshot.Studies))
	for _, study := range snapshot.Studies {
		seen[study.StudyID] = true
	}
	for start := 0; start < len(ids); start += 500 {
		chunk := ids[start:min(start+500, len(ids))]
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")
		args := make([]any, 0, len(chunk)+1)
		args = append(args, userID)
		for _, id := range chunk {
			args = append(args, id)
		}
		rows, err := tx.QueryContext(ctx,
			`SELECT study_id, title, color, deleted, updated_at FROM user_studies WHERE lichess_id = ? AND study_id IN (`+placeholders+`)`, args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			study, err := scanStudy(rows)
			if err != nil {
				rows.Close()
				return err
			}
			if !seen[study.StudyID] {
				seen[study.StudyID] = true
				snapshot.Studies = append(snapshot.Studies, study)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
	}
	return nil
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

func appendLosingProgress(ctx context.Context, tx *sql.Tx, userID string, keys []string, snapshot *Snapshot) error {
	seen := make(map[string]bool, len(snapshot.Progress))
	for _, card := range snapshot.Progress {
		seen[card.CardKey] = true
	}
	for start := 0; start < len(keys); start += 500 {
		chunk := keys[start:min(start+500, len(keys))]
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")
		args := make([]any, 0, len(chunk)+1)
		args = append(args, userID)
		for _, key := range chunk {
			args = append(args, key)
		}
		rows, err := tx.QueryContext(ctx,
			`SELECT card_key, due_at, interval, reviews, lapses, reviewed_at, deleted FROM card_progress WHERE lichess_id = ? AND card_key IN (`+placeholders+`)`, args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			card, err := scanCard(rows)
			if err != nil {
				rows.Close()
				return err
			}
			if !seen[card.CardKey] {
				seen[card.CardKey] = true
				snapshot.Progress = append(snapshot.Progress, card)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
	}
	return nil
}
