package store

import (
	"context"
	"testing"
)

func TestSyncStatsLastWriteWinsAndDelta(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	createUser(t, s, "alice", "tok")

	// Empty state omits stats entirely.
	empty, err := s.Changes(ctx, "alice", 0)
	if err != nil || empty.Stats != nil {
		t.Fatalf("expected no stats initially, got %+v err=%v", empty.Stats, err)
	}

	created, err := s.Sync(ctx, "alice", SyncInput{
		Since: 0,
		Stats: &UserStats{TotalPoints: 100, StreakDays: 3, LastDay: "2026-12-28", UpdatedAt: 2000},
	})
	if err != nil || created.Stats == nil || created.Stats.TotalPoints != 100 {
		t.Fatalf("created stats = %+v, err=%v", created.Stats, err)
	}

	// Older updatedAt loses; the POST response still returns the winning stats row.
	stale, err := s.Sync(ctx, "alice", SyncInput{
		Since: created.Seq,
		Stats: &UserStats{TotalPoints: 999, StreakDays: 1, LastDay: "2026-12-20", UpdatedAt: 1000},
	})
	if err != nil {
		t.Fatal(err)
	}
	if stale.Stats == nil || stale.Stats.TotalPoints != 100 {
		t.Fatalf("losing push should receive winning stats in POST response: %+v", stale.Stats)
	}

	// New device with cursor 0 sees the winning row and advances mirror.
	fresh, err := s.Changes(ctx, "alice", 0)
	if err != nil || fresh.Stats == nil || fresh.Stats.TotalPoints != 100 || fresh.Stats.StreakDays != 3 {
		t.Fatalf("fresh pull stats = %+v, err=%v", fresh.Stats, err)
	}

	// Pull since current seq returns nil stats when nothing newer was written.
	noChange, err := s.Changes(ctx, "alice", fresh.Seq)
	if err != nil || noChange.Stats != nil {
		t.Fatalf("expected no stats delta, got %+v err=%v", noChange.Stats, err)
	}
}
