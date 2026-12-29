package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestEpochSurvivesReopenAndChangesOnDatabaseRecreation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bookworm.db")
	ctx := context.Background()

	first, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.UpsertUser(ctx, User{LichessID: "alice", Username: "alice"}); err != nil {
		t.Fatal(err)
	}
	changes, err := first.Sync(ctx, "alice", SyncInput{Since: 0})
	if err != nil {
		t.Fatal(err)
	}
	synced, err := first.Sync(ctx, "alice", SyncInput{
		Stats: &UserStats{TotalPoints: 10, StreakDays: 1, LastDay: "2026-12-29", UpdatedAt: 1000},
	})
	if err != nil {
		t.Fatal(err)
	}
	epoch := changes.Epoch
	if epoch == "" || synced.Epoch != epoch {
		t.Fatalf("epoch mismatch between snapshots: %+v vs %+v", changes, synced)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	reopenSnap, err := reopened.Sync(ctx, "alice", SyncInput{Since: 0})
	if err != nil {
		t.Fatal(err)
	}
	if reopenSnap.Epoch != epoch {
		t.Fatalf("epoch changed on reopen: %q -> %q", epoch, reopenSnap.Epoch)
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}

	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(path + suffix); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	recreated, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer recreated.Close()
	if err := recreated.UpsertUser(ctx, User{LichessID: "alice", Username: "alice"}); err != nil {
		t.Fatal(err)
	}
	freshSnap, err := recreated.Sync(ctx, "alice", SyncInput{Since: 0})
	if err != nil {
		t.Fatal(err)
	}
	if freshSnap.Epoch == "" || freshSnap.Epoch == epoch {
		t.Fatalf("expected new epoch after DB recreation, got %q (old %q)", freshSnap.Epoch, epoch)
	}
}
