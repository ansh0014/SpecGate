package tests

import (
	"strings"
	"testing"
	"time"

	"github.com/specgate/specgate/services/verifier/internal/services"
	"github.com/specgate/specgate/services/verifier/internal/types"
)

func TestCriticalRuleFailsAndWarningDoesNot(t *testing.T) {
	contract := types.ContextContract{IssueKey: "SG-1", ContractHash: strings.Repeat("a", 64), SourceFingerprint: strings.Repeat("b", 64), CompiledAt: time.Now().UTC().Format(time.RFC3339), Status: "READY", Guardrails: []types.GuardrailRule{
		{ID: "no-fmt", Type: "FORBID_IMPORT", Pattern: "fmt", Severity: "CRITICAL", SourceTier: 3, SourceRef: "SG-1"},
		{ID: "test", Type: "REQUIRE_TEST", Pattern: "*_test.go", Severity: "WARNING", SourceTier: 3, SourceRef: "SG-1"},
	}}
	request := types.VerifyRequest{Contract: contract, CommitSHA: "abc123", UnifiedDiff: "diff --git a/main.go b/main.go\n+++ b/main.go\n@@ -0,0 +1 @@\n+import \"fmt\"\n"}
	card, err := services.Verify(request)
	if err != nil {
		t.Fatal(err)
	}
	if card.Verdict != "FAIL" || card.CriticalFailures != 1 || card.Warnings != 1 {
		t.Fatalf("unexpected scorecard: %+v", card)
	}
}
