package tests

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/specgate/specgate/cli/internal/localdb"
	"github.com/specgate/specgate/shared/go/types"
)

func TestLocalDBMigrationsContractsFTS5AndSyncQueue(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), ".specgate", "local.db")

	store, err := localdb.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("open localdb failed: %v", err)
	}
	defer func() { _ = store.Close() }()

	contract := types.ContextContract{
		RepositoryID:      "org/specgate",
		PolicyRevision:    3,
		PolicyTreeHash:    strings.Repeat("a", 40),
		ContractHash:      strings.Repeat("b", 64),
		SourceFingerprint: strings.Repeat("c", 64),
		Status:            "READY",
		CompiledAt:        time.Now().UTC().Format(time.RFC3339),
	}
	if err := store.SaveContract(ctx, "org/specgate", contract); err != nil {
		t.Fatalf("SaveContract failed: %v", err)
	}

	loaded, ok, err := store.LoadContract(ctx, "org/specgate")
	if err != nil || !ok {
		t.Fatalf("LoadContract failed: ok=%v err=%v", ok, err)
	}
	if loaded.ContractHash != contract.ContractHash || loaded.PolicyRevision != 3 {
		t.Fatalf("unexpected loaded contract: %+v", loaded)
	}

	lesson := localdb.LocalLesson{
		ID:        "lesson-1",
		AppliesTo: "services/api-gateway/**",
		Title:     "Proxy rate limiting",
		Content:   "Always use verified JWT tenant_id instead of raw RemoteAddr or X-Tenant-Id behind reverse proxy.",
	}
	if err := store.AddLesson(ctx, lesson); err != nil {
		t.Fatalf("AddLesson failed: %v", err)
	}

	matches, err := store.SearchLessons(ctx, "RemoteAddr", 5)
	if err != nil || len(matches) != 1 || matches[0].ID != "lesson-1" {
		t.Fatalf("FTS5 search failed: matches=%+v err=%v", matches, err)
	}
	hyphenMatches, err := store.SearchLessons(ctx, "X-Tenant-Id", 5)
	if err != nil || len(hyphenMatches) != 1 || hyphenMatches[0].ID != "lesson-1" {
		t.Fatalf("FTS5 hyphenated search failed: matches=%+v err=%v", hyphenMatches, err)
	}

	if err := store.SaveWorktreeTask(ctx, "agent/task-1", "/tmp/wt-1", contract.ContractHash, "services/verifier/**"); err != nil {
		t.Fatalf("SaveWorktreeTask failed: %v", err)
	}
	if err := store.DeleteWorktreeTask(ctx, "agent/task-1"); err != nil {
		t.Fatalf("DeleteWorktreeTask failed: %v", err)
	}

	if err := store.EnqueueSync(ctx, "lesson", lesson); err != nil {
		t.Fatalf("EnqueueSync failed: %v", err)
	}
	pending, err := store.PendingSyncCount(ctx)
	if err != nil || pending != 1 {
		t.Fatalf("expected 1 pending sync item, got %d (err=%v)", pending, err)
	}
}
