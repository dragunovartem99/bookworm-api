package store

import (
	"context"
	"testing"
)

func TestSyncStatsLastWriteWinsAndAlwaysReturned(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	createUser(t, s, "alice", "tok")

	// Empty state omits stats entirely.
	empty, err := s.Sync(ctx, "alice", SyncInput{Since: 0})
	if err != nil || empty.Stats != nil {
		t.Fatalf("expected no stats initially, got %+v err=%v", empty.Stats, err)
	}

	// Stats-only pushes do not advance the row sequence cursor.
	created, err := s.Sync(ctx, "alice", SyncInput{
		Since: 0,
		Stats: &UserStats{TotalPoints: 100, StreakDays: 3, LastDay: "2026-12-28", UpdatedAt: 2000},
	})
	if err != nil || created.Stats == nil || created.Stats.TotalPoints != 100 || created.Seq != 0 {
		t.Fatalf("created stats = %+v, err=%v", created, err)
	}

	// Older updatedAt loses; the POST response still returns the winning stats row.
	stale, err := s.Sync(ctx, "alice", SyncInput{
		Since: created.Seq,
		Stats: &UserStats{TotalPoints: 999, StreakDays: 1, LastDay: "2026-12-20", UpdatedAt: 1000},
	})
	if err != nil {
		t.Fatal(err)
	}
	if stale.Stats == nil || stale.Stats.TotalPoints != 100 || stale.Seq != created.Seq {
		t.Fatalf("losing push should receive winning stats in POST response: %+v", stale)
	}

	// Every response carries current stats even when cursor is up to date.
	noChange, err := s.Sync(ctx, "alice", SyncInput{Since: stale.Seq})
	if err != nil || noChange.Stats == nil || noChange.Stats.TotalPoints != 100 || noChange.Stats.StreakDays != 3 {
		t.Fatalf("expected current stats on up-to-date pull, got %+v err=%v", noChange, err)
	}
}
