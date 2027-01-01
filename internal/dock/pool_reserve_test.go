package dock

import (
	"fmt"
	"os"
	"testing"
	"time"
)

func TestDefaultReserveSeconds(t *testing.T) {
	if ReserveSeconds != 1800 {
		t.Fatalf("expected ReserveSeconds=1800 (30m), got %d", ReserveSeconds)
	}
	t.Setenv("GEMINI_APP_RUN_RESERVE_SEC", "")
	eng := NewEngine(EngineConfig{StateDir: t.TempDir()})
	if got := eng.reserveSeconds(); got != 1800 {
		t.Fatalf("expected default engine reserveSeconds=1800, got %v", got)
	}

	t.Setenv("GEMINI_APP_RUN_RESERVE_SEC", "900")
	if got := eng.reserveSeconds(); got != 900 {
		t.Fatalf("expected env override reserveSeconds=900, got %v", got)
	}
}

func TestPruneIdlePoolEntriesReclaimsStaleReservedSlots(t *testing.T) {
	mountA := t.TempDir()
	mountB := t.TempDir()
	now := time.Now()
	nowTS := float64(now.UnixNano()) / 1e9
	trueVal := true

	pool := &PoolState{
		Conversations: map[string]*PoolEntry{
			"busy_live": {
				MountDir:   mountA,
				Status:     "busy",
				BusyPID:    os.Getpid(),
				TaskID:     "task-live",
				Turns:      2,
				LastUsedTS: nowTS - 5000,
			},
			"other_mount_reserved": {
				MountDir:      mountB,
				Status:        "idle",
				Turns:         1,
				LastUsedTS:    nowTS - 1000,
				LastDone:      &trueVal,
				LastOutcome:   "done",
				ReservedUntil: nowTS + 600,
			},
		},
	}

	// Populate 20 non-busy reserved slots under mountA:
	// r00 is oldest (nowTS - 200), r19 is newest (nowTS - 10).
	const totalReserved = 20
	for i := 0; i < totalReserved; i++ {
		cid := fmt.Sprintf("r%02d", i)
		pool.Conversations[cid] = &PoolEntry{
			MountDir:      mountA,
			Status:        "idle",
			Turns:         1,
			LastUsedTS:    nowTS - float64((totalReserved-i)*10),
			LastDone:      &trueVal,
			LastOutcome:   "done",
			ReservedUntil: nowTS + 600,
		}
	}

	const idleLimit = 3
	pruned := PruneIdlePoolEntries(pool, idleLimit, now)
	wantPruned := totalReserved - MaxReservedPerMount - idleLimit
	if pruned != wantPruned {
		t.Fatalf("expected %d stale reserved slots pruned, got %d", wantPruned, pruned)
	}

	// Live busy slot and other mount slot must remain untouched.
	if _, ok := pool.Conversations["busy_live"]; !ok {
		t.Fatalf("live busy slot must never be pruned")
	}
	if _, ok := pool.Conversations["other_mount_reserved"]; !ok {
		t.Fatalf("reserved slot in another mount must remain untouched")
	}

	// Newest MaxReservedPerMount slots (r12..r19) must remain reserved.
	firstKeptReserved := totalReserved - MaxReservedPerMount
	for i := firstKeptReserved; i < totalReserved; i++ {
		cid := fmt.Sprintf("r%02d", i)
		entry, ok := pool.Conversations[cid]
		if !ok {
			t.Fatalf("newest reserved slot %s was unexpectedly pruned", cid)
		}
		if entry.ReservedUntil <= nowTS {
			t.Fatalf("newest reserved slot %s should stay reserved, got ReservedUntil=%v", cid, entry.ReservedUntil)
		}
	}

	// Next idleLimit slots (r09..r11) should be unreserved and retained as reusable idle slots.
	firstKeptIdle := firstKeptReserved - idleLimit
	for i := firstKeptIdle; i < firstKeptReserved; i++ {
		cid := fmt.Sprintf("r%02d", i)
		entry, ok := pool.Conversations[cid]
		if !ok {
			t.Fatalf("expected unreserved idle slot %s to be retained for reuse", cid)
		}
		if entry.ReservedUntil != 0 {
			t.Fatalf("expected unreserved idle slot %s to have ReservedUntil=0, got %v", cid, entry.ReservedUntil)
		}
	}

	// Oldest slots (r00..r08) must be pruned so total slots under mountA stay bounded.
	for i := 0; i < firstKeptIdle; i++ {
		cid := fmt.Sprintf("r%02d", i)
		if _, ok := pool.Conversations[cid]; ok {
			t.Fatalf("expected oldest stale reserved slot %s to be pruned", cid)
		}
	}
}
