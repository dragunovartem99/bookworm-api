package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestSchemaIsCleanAndReopenable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bookworm.db")
	ctx := context.Background()

	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	createUser(t, s, "alice", "tok")
	if _, err := s.Sync(ctx, "alice", SyncInput{
		Studies: []Study{{StudyID: "abcdefgh", Title: "Sicilian", UpdatedAt: 10}},
	}); err != nil {
		t.Fatal(err)
	}
	s.Close()

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	snap, err := reopened.Sync(ctx, "alice", SyncInput{Since: 0})
	if err != nil || len(snap.Studies) != 1 || snap.Studies[0].Title != "Sicilian" {
		t.Fatalf("existing data lost on reopen: %+v err=%v", snap, err)
	}
}

func TestSyncTombstonesStudyLWWStatsAndNoopCursor(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	createUser(t, s, "alice", "tok")

	created, err := s.Sync(ctx, "alice", SyncInput{
		Studies: []Study{{StudyID: "abcdefgh", Title: "Old", UpdatedAt: 1000}},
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
		Studies: []Study{{StudyID: "abcdefgh", Title: "Stale", UpdatedAt: 500}},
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
		Studies: []Study{{StudyID: "abcdefgh", Title: "Old", Deleted: true, UpdatedAt: 3000}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, card := range del.Progress {
		if card.CardKey == "abcdefgh:1:white:e2e4" && !card.Deleted {
			t.Fatalf("deleted study card stayed active: %+v", del.Progress)
		}
	}

	noop, err := s.Sync(ctx, "alice", SyncInput{Since: del.Seq})
	if err != nil || noop.Seq != del.Seq || len(noop.Progress) != 0 || len(noop.Studies) != 0 {
		t.Fatalf("no-op sync advanced cursor: %+v %v", noop, err)
	}
}
