package tests

import (
	"strings"
	"testing"
	"time"

	"github.com/specgate/specgate/services/verifier/internal/services"
	"github.com/specgate/specgate/shared/go/types"
)

func TestCriticalRuleFailsAndPolicyTamperDetected(t *testing.T) {
	contract := types.ContextContract{
		TenantID:          "tenant-1",
		RepositoryID:      "org/specgate",
		PolicyRevision:    2,
		PolicyTreeHash:    strings.Repeat("c", 40),
		ContractHash:      strings.Repeat("a", 64),
		SourceFingerprint: strings.Repeat("b", 64),
		CompiledAt:        time.Now().UTC().Format(time.RFC3339),
		Status:            "READY",
		Guardrails: []types.GuardrailRule{
			{ID: "no-fmt", Type: "FORBID_IMPORT", Pattern: "fmt", Severity: "CRITICAL", SourceTier: 3, SourceRef: "docs/adr/001.md"},
			{ID: "test", Type: "REQUIRE_TEST", Pattern: "*_test.go", Severity: "WARNING", SourceTier: 3, SourceRef: "docs/adr/001.md"},
		},
	}
	request := types.VerifyRequest{
		Contract: contract,
		BaseSHA:  "1111111",
		HeadSHA:  "2222222",
		UnifiedDiff: "diff --git a/main.go b/main.go\n+++ b/main.go\n@@ -0,0 +1 @@\n+import \"fmt\"\n" +
			"diff --git a/.specgate/rules.yaml b/.specgate/rules.yaml\n+++ b/.specgate/rules.yaml\n@@ -0,0 +1 @@\n+# tweak\n",
	}
	card, err := services.Verify(request)
	if err != nil {
		t.Fatal(err)
	}
	if card.Verdict != "FAIL" || card.CriticalFailures != 1 || card.Warnings != 1 || !card.PolicyModified {
		t.Fatalf("unexpected scorecard: %+v", card)
	}
}
