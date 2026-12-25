package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/specgate/specgate/cli/internal/mcp"
	"github.com/specgate/specgate/cli/internal/policy"
)

func TestCompileRulesParsesDirectivesAndSeverity(t *testing.T) {
	rules := `
# Guardrails
FORBID_IMPORT[CRITICAL]: github.com/legacy/pkg
REQUIRE_TEST[WARNING]: **/*_test.go
AC: Rejects invalid input
`
	contract, err := policy.CompileRules("org/demo", ".specgate/rules.md", strings.Repeat("a", 40), rules, "[]")
	if err != nil {
		t.Fatal(err)
	}
	if len(contract.Guardrails) != 2 || len(contract.AcceptanceCriteria) != 1 {
		t.Fatalf("unexpected contract: %+v", contract)
	}
	if contract.Guardrails[0].Severity != "CRITICAL" || contract.Guardrails[1].Severity != "WARNING" {
		t.Fatalf("wrong severities: %+v", contract.Guardrails)
	}
}

func TestMCPStdioInitializeListAndVerify(t *testing.T) {
	repoDir := t.TempDir()
	specDir := filepath.Join(repoDir, ".specgate")
	if err := os.MkdirAll(specDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(specDir, "rules.md"), []byte("FORBID_IMPORT[CRITICAL]: fmt\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"verify_diff_against_contract","arguments":{"unifiedDiff":"diff --git a/main.go b/main.go\n+++ b/main.go\n@@ -0,0 +1 @@\n+import \"fmt\"\n"}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	srv := mcp.NewServer(repoDir, "0.2.0-test")
	if err := srv.Serve(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatal(err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 JSON-RPC responses, got %d:\n%s", len(lines), out.String())
	}

	var verifyResp struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[2]), &verifyResp); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(verifyResp.Result.Content[0].Text, `"verdict":"FAIL"`) {
		t.Fatalf("expected FAIL scorecard in MCP tool output, got %s", verifyResp.Result.Content[0].Text)
	}
}
