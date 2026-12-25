package tests

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/specgate/specgate/services/verifier/internal/verifier"
	"github.com/specgate/specgate/shared/go/types"
)

func baseContract(rules []types.GuardrailRule, exceptions []types.PolicyException) types.ContextContract {
	return types.ContextContract{
		TenantID:          "tenant-1",
		RepositoryID:      "org/specgate",
		PolicyRevision:    2,
		PolicyTreeHash:    strings.Repeat("c", 40),
		ContractHash:      strings.Repeat("a", 64),
		SourceFingerprint: strings.Repeat("b", 64),
		CompiledAt:        time.Now().UTC().Format(time.RFC3339),
		Status:            "READY",
		Guardrails:        rules,
		Exceptions:        exceptions,
	}
}

func TestInputAndOutputGuardrailsDetectTamperAndViolations(t *testing.T) {
	contract := baseContract([]types.GuardrailRule{
		{ID: "no-fmt", Type: "FORBID_IMPORT", Pattern: "fmt", Severity: "CRITICAL", SourceTier: 3, SourceRef: "docs/adr/001.md"},
		{ID: "test", Type: "REQUIRE_TEST", Pattern: "*_test.go", Severity: "WARNING", SourceTier: 3, SourceRef: "docs/adr/001.md"},
	}, nil)

	request := types.VerifyRequest{
		Contract: contract,
		BaseSHA:  "1111111",
		HeadSHA:  "2222222",
		UnifiedDiff: "diff --git a/main.go b/main.go\n+++ b/main.go\n@@ -0,0 +1 @@\n+import \"fmt\"\n" +
			"diff --git a/.specgate/rules.yaml b/.specgate/rules.yaml\n+++ b/.specgate/rules.yaml\n@@ -0,0 +1 @@\n+# tweak\n",
	}

	card, err := verifier.Verify(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	// Expect 2 CRITICAL (POLICY_TAMPERED from Input Guardrails + no-fmt from Output Guardrails) and 1 WARNING (test)
	if card.Verdict != "FAIL" || card.CriticalFailures != 2 || card.Warnings != 1 || !card.PolicyModified {
		t.Fatalf("unexpected scorecard: %+v", card)
	}
}

func TestTimeBoundedExceptionWaivesOnlyBeforeExpiry(t *testing.T) {
	rule := []types.GuardrailRule{
		{ID: "no-fmt", Type: "FORBID_IMPORT", Pattern: "fmt", Severity: "CRITICAL", SourceTier: 3, SourceRef: "docs/adr/001.md"},
	}
	diff := "diff --git a/legacy/app.go b/legacy/app.go\n+++ b/legacy/app.go\n@@ -0,0 +1 @@\n+import \"fmt\"\n"

	active := baseContract(rule, []types.PolicyException{{
		ID: "exc-1", RuleID: "no-fmt", PathGlob: "legacy/**",
		Reason: "migration window", ApprovedBy: "lead",
		ExpiresAt: time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339),
	}})
	passCard, err := verifier.Verify(context.Background(), types.VerifyRequest{
		Contract: active, BaseSHA: "1111111", HeadSHA: "2222222", UnifiedDiff: diff,
	})
	if err != nil {
		t.Fatal(err)
	}
	if passCard.Verdict != "PASS" || passCard.CriticalFailures != 0 {
		t.Fatalf("expected active exception to waive violation, got %+v", passCard)
	}

	expired := baseContract(rule, []types.PolicyException{{
		ID: "exc-2", RuleID: "no-fmt", PathGlob: "legacy/**",
		Reason: "expired window", ApprovedBy: "lead",
		ExpiresAt: time.Now().UTC().Add(-1 * time.Hour).Format(time.RFC3339),
	}})
	failCard, err := verifier.Verify(context.Background(), types.VerifyRequest{
		Contract: expired, BaseSHA: "1111111", HeadSHA: "2222222", UnifiedDiff: diff,
	})
	if err != nil {
		t.Fatal(err)
	}
	if failCard.Verdict != "FAIL" || failCard.CriticalFailures != 1 {
		t.Fatalf("expected expired exception to fail, got %+v", failCard)
	}
}

func TestScopedGoASTIgnoresUntouchedLegacyLines(t *testing.T) {
	contract := baseContract([]types.GuardrailRule{
		{ID: "no-exec", Type: "FORBID_PATTERN", Pattern: `exec\.Command`, Severity: "CRITICAL", SourceTier: 2, SourceRef: "docs/adr/002.md"},
	}, nil)

	fullFile := `package main

import "os/exec"

func legacy() { _ = exec.Command("echo", "old") }
func safeNew() string { return "ok" }
`
	// Diff only adds line 6 (safeNew); line 5 (legacy exec.Command) is untouched.
	diff := "diff --git a/app.go b/app.go\n--- a/app.go\n+++ b/app.go\n@@ -5,1 +5,2 @@\n func legacy() { _ = exec.Command(\"echo\", \"old\") }\n+func safeNew() string { return \"ok\" }\n"

	card, err := verifier.Verify(context.Background(), types.VerifyRequest{
		Contract:    contract,
		BaseSHA:     "1111111",
		HeadSHA:     "2222222",
		UnifiedDiff: diff,
		Files:       map[string]string{"app.go": fullFile},
	})
	if err != nil {
		t.Fatal(err)
	}
	if card.Verdict != "PASS" || len(card.Violations) != 0 {
		t.Fatalf("expected untouched legacy line to be ignored, got %+v", card.Violations)
	}
}

func TestWorkerPoolConcurrentSubmitAndGracefulShutdown(t *testing.T) {
	pool := verifier.NewPool(4, 32)
	contract := baseContract([]types.GuardrailRule{
		{ID: "no-fmt", Type: "FORBID_IMPORT", Pattern: "fmt", Severity: "CRITICAL", SourceTier: 3, SourceRef: "docs/adr/001.md"},
	}, nil)
	request := types.VerifyRequest{
		Contract:    contract,
		BaseSHA:     "1111111",
		HeadSHA:     "2222222",
		UnifiedDiff: "diff --git a/main.go b/main.go\n+++ b/main.go\n@@ -0,0 +1 @@\n+import \"fmt\"\n",
	}

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			card, err := pool.Submit(context.Background(), request)
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if card.Verdict != "FAIL" || card.CriticalFailures != 1 {
				t.Errorf("unexpected scorecard: %+v", card)
			}
		}()
	}
	wg.Wait()

	pool.Shutdown()

	_, err := pool.Submit(context.Background(), request)
	var apiErr types.APIError
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 after shutdown, got %v", err)
	}
}
