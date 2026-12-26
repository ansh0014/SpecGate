package commands

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/specgate/specgate/cli/internal/git"
	"github.com/specgate/specgate/cli/internal/localdb"
	"github.com/specgate/specgate/cli/internal/policy"
	"github.com/specgate/specgate/shared/go/engine"
	"github.com/specgate/specgate/shared/go/types"
)

const (
	cliEngineName    = "cli-local"
	cliMaxViolations = 100
)

func RunVerify(ctx context.Context, version string, args []string) int {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	baseRef := fs.String("base", "main", "trusted base Git ref for policy and diff")
	asJSON := fs.Bool("json", false, "output scorecard as JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 3
	}
	repoRoot, err := git.RepoRoot(ctx, cwd)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: not inside a git repository: %v\n", err)
		return 3
	}

	scorecard, err := VerifyRepository(ctx, repoRoot, *baseRef, version)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 2
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(scorecard); err != nil {
			fmt.Fprintf(os.Stderr, "error encoding scorecard: %v\n", err)
			return 3
		}
	} else {
		printHumanScorecard(scorecard)
	}

	if scorecard.Verdict == "FAIL" {
		return 1
	}
	return 0
}

// VerifyRepository runs the shared deterministic Input + Output guardrail engine locally.
func VerifyRepository(ctx context.Context, repoRoot, baseRef, version string) (types.Scorecard, error) {
	repoID := filepath.Base(repoRoot)
	contract, err := policy.LoadFromRef(ctx, repoRoot, repoID, baseRef)
	if err != nil {
		return types.Scorecard{}, err
	}

	rawDiff, err := git.Diff(ctx, repoRoot, baseRef)
	if err != nil {
		return types.Scorecard{}, err
	}
	parsedDiff, err := engine.ParseUnifiedDiff(rawDiff)
	if err != nil {
		return types.Scorecard{}, err
	}

	baseSHA, _ := git.ResolveRef(ctx, repoRoot, baseRef)
	headSHA, _ := git.ResolveRef(ctx, repoRoot, "HEAD")

	goFiles := loadTouchedGoFiles(repoRoot, parsedDiff.Files)

	inputResult, err := engine.RunInputGuardrails(contract, parsedDiff, time.Now().UTC())
	if err != nil {
		return types.Scorecard{}, err
	}
	violations, err := engine.RunOutputGuardrails(ctx, contract, parsedDiff, goFiles, inputResult, cliMaxViolations)
	if err != nil {
		return types.Scorecard{}, err
	}

	criticalCount, warningCount := 0, 0
	for _, v := range violations {
		if v.Severity == "CRITICAL" {
			criticalCount++
		} else {
			warningCount++
		}
	}
	verdict := "PASS"
	if criticalCount > 0 {
		verdict = "FAIL"
	}

	diffHash := sha256.Sum256([]byte(rawDiff))
	scorecard := types.Scorecard{
		RepositoryID:     repoID,
		Verdict:          verdict,
		Mode:             "OFFLINE_CACHED",
		PolicyRevision:   contract.PolicyRevision,
		PolicyTreeHash:   contract.PolicyTreeHash,
		PolicyModified:   inputResult.PolicyModified,
		ContractHash:     contract.ContractHash,
		BaseSHA:          baseSHA,
		HeadSHA:          headSHA,
		DiffHash:         hex.EncodeToString(diffHash[:]),
		Engine:           cliEngineName,
		VerifierVersion:  version,
		RulesEvaluated:   len(contract.Guardrails),
		CriticalFailures: criticalCount,
		Warnings:         warningCount,
		Violations:       violations,
		ACEvidence:       []types.ACEvidence{},
		VerifiedAt:       time.Now().UTC().Format(time.RFC3339Nano),
	}

	persistLocalVerification(ctx, repoRoot, repoID, contract, scorecard)
	return scorecard, nil
}

func persistLocalVerification(ctx context.Context, repoRoot, repoID string, contract types.ContextContract, scorecard types.Scorecard) {
	store, err := localdb.Open(ctx, localdb.DefaultPath(repoRoot))
	if err != nil {
		return
	}
	defer func() { _ = store.Close() }()
	_ = store.SaveContract(ctx, repoID, contract)
	_ = store.EnqueueSync(ctx, "scorecard", scorecard)
}

func loadTouchedGoFiles(repoRoot string, files []string) map[string]string {
	loaded := make(map[string]string)
	for _, rel := range files {
		if filepath.Ext(rel) != ".go" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(repoRoot, filepath.FromSlash(rel)))
		if err == nil {
			loaded[rel] = string(data)
		}
	}
	return loaded
}

func printHumanScorecard(card types.Scorecard) {
	fmt.Fprintf(os.Stdout, "SpecGate Verification: %s (%s)\n", card.Verdict, card.Mode)
	fmt.Fprintf(os.Stdout, "Rules: %d | Critical: %d | Warnings: %d | PolicyModified: %t\n",
		card.RulesEvaluated, card.CriticalFailures, card.Warnings, card.PolicyModified)
	for _, v := range card.Violations {
		fmt.Fprintf(os.Stdout, "  [%s] %s:%d (%s) %s\n", v.Severity, v.File, v.Line, v.RuleID, v.Message)
	}
}
