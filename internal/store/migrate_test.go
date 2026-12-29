package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func TestMigrationFromUnversionedDatabaseWithStatsTable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prod-like.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(schemaV1); err != nil {
		t.Fatal(err)
	}
	// Simulate a production DB after PR #1: user_version is still 0 and user_stats has data.
	if _, err := db.Exec(`
INSERT INTO users (lichess_id, username, seq, created_at) VALUES ('alice', 'alice', 7, 1000);
INSERT INTO user_studies (lichess_id, study_id, title, color, seq) VALUES ('alice', 'abcdefgh', 'Sicilian', 'white', 3);
INSERT INTO card_progress (lichess_id, card_key, due_at, interval, reviews, lapses, reviewed_at, seq)
VALUES ('alice', 'c1', 2000, 2, 1, 0, 1500, 3);
INSERT INTO user_stats (lichess_id, total_points, streak_days, last_day, updated_at, seq)
VALUES ('alice', 50, 4, '2026-12-29', 1500, 3);
PRAGMA user_version = 0;
`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open migrated database: %v", err)
	}
	defer s.Close()

	ctx := context.Background()
	snap, err := s.Changes(ctx, "alice", 0)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Seq != 7 || len(snap.Studies) != 1 || len(snap.Progress) != 1 {
		t.Fatalf("existing data lost: %+v", snap)
	}
	if snap.Studies[0].UpdatedAt != 0 || snap.Progress[0].Deleted || snap.Stats == nil || snap.Stats.TotalPoints != 50 {
		t.Fatalf("unexpected defaults or lost stats: %+v", snap)
	}

	s2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen migrated database: %v", err)
	}
	s2.Close()
}

func TestSyncTombstonesStudyLWWStatsAndNoopCursor(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	createUser(t, s, "alice", "tok")

	created, err := s.Sync(ctx, "alice", SyncInput{
		Studies: []Study{{StudyID: "abcdefgh", Title: "Old", Color: "white", UpdatedAt: 1000}},
		Progress: []CardProgress{
			{CardKey: "abcdefgh:1:white:e2e4", DueAt: 5000, Interval: 1, ReviewedAt: 900},
			{CardKey: "other:1:white:e2e4", DueAt: 5000, Interval: 1, ReviewedAt: 900},
		},
		Stats: &UserStats{TotalPoints: 10, StreakDays: 1, LastDay: "2026-12-29", UpdatedAt: 1000},
	})
	if err != nil || created.Stats == nil || created.Stats.TotalPoints != 10 {
		t.Fatalf("initial sync failed: %+v %v", created, err)
	}

	staleStudy, err := s.Sync(ctx, "alice", SyncInput{
		Studies: []Study{{StudyID: "abcdefgh", Title: "Stale", Color: "black", UpdatedAt: 500}},
	})
	if err != nil || len(staleStudy.Studies) != 1 || staleStudy.Studies[0].Title != "Old" {
		t.Fatalf("study LWW failed: %+v %v", staleStudy.Studies, err)
	}

	cardReset, err := s.Sync(ctx, "alice", SyncInput{
		Progress: []CardProgress{{CardKey: "other:1:white:e2e4", ReviewedAt: 2000, Deleted: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	foundTombstone := false
	for _, card := range cardReset.Progress {
		if card.CardKey == "other:1:white:e2e4" && card.Deleted && card.ReviewedAt == 2000 {
			foundTombstone = true
		}
	}
	if !foundTombstone {
		t.Fatalf("card tombstone missing: %+v", cardReset.Progress)
	}

	del, err := s.Sync(ctx, "alice", SyncInput{
		Studies: []Study{{StudyID: "abcdefgh", Title: "Old", Color: "white", Deleted: true, UpdatedAt: 3000}},
	})
	if err != nil {
		t.Fatal(err)
	}
	cascadeFound := false
	for _, card := range del.Progress {
		if card.CardKey == "abcdefgh:1:white:e2e4" && card.Deleted {
			cascadeFound = true
		}
	}
	if !cascadeFound {
		t.Fatalf("study deletion did not tombstone card progress: %+v", del.Progress)
	}

	noop, err := s.Sync(ctx, "alice", SyncInput{Since: del.Seq})
	if err != nil || noop.Seq != del.Seq || len(noop.Progress) != 0 || len(noop.Studies) != 0 {
		t.Fatalf("no-op sync advanced cursor: %+v %v", noop, err)
	}
}
