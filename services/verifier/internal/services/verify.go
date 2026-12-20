package services

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"time"

	"github.com/specgate/specgate/services/verifier/internal/config"
	"github.com/specgate/specgate/services/verifier/internal/engine"
	"github.com/specgate/specgate/services/verifier/internal/types"
)

func Verify(req types.VerifyRequest) (types.Scorecard, error) {
	c := req.Contract
	invalid := func(message string) error {
		return types.APIError{Code: "INVALID_REQUEST", Message: message, Status: http.StatusBadRequest}
	}
	sha := regexp.MustCompile(`^[0-9a-f]{64}$`)
	if c.IssueKey == "" || req.CommitSHA == "" || !sha.MatchString(c.ContractHash) || !sha.MatchString(c.SourceFingerprint) {
		return types.Scorecard{}, invalid("issueKey, commitSha, contractHash, and sourceFingerprint are required; hashes must be SHA-256")
	}
	if _, err := time.Parse(time.RFC3339Nano, c.CompiledAt); err != nil {
		return types.Scorecard{}, invalid("compiledAt must be RFC3339")
	}
	if c.Status != "READY" {
		return types.Scorecard{}, types.APIError{Code: "CONTRACT_NOT_READY", Message: "contract status is not READY", Status: http.StatusConflict}
	}
	if req.PRURL != "" {
		parsed, err := url.ParseRequestURI(req.PRURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return types.Scorecard{}, invalid("prUrl must be an HTTP(S) URL")
		}
	}
	if req.UnifiedDiff == "" {
		return types.Scorecard{}, invalid("unifiedDiff is required")
	}
	for _, rule := range c.Guardrails {
		if rule.ID == "" || rule.Pattern == "" || rule.SourceRef == "" || rule.SourceTier < 1 || rule.SourceTier > 4 {
			return types.Scorecard{}, invalid("guardrail fields, sourceTier, and sourceRef are invalid")
		}
	}
	knownCriteria := map[string]bool{}
	for _, criterion := range c.AcceptanceCriteria {
		if criterion.ID == "" || criterion.Description == "" || knownCriteria[criterion.ID] {
			return types.Scorecard{}, invalid("acceptance criteria IDs and descriptions must be unique and nonempty")
		}
		knownCriteria[criterion.ID] = true
	}
	seenEvidence := map[string]bool{}
	for _, evidence := range req.ACEvidence {
		if !knownCriteria[evidence.CriterionID] || evidence.Evidence == "" || seenEvidence[evidence.CriterionID] {
			return types.Scorecard{}, invalid(fmt.Sprintf("invalid or duplicate AC evidence for %q", evidence.CriterionID))
		}
		seenEvidence[evidence.CriterionID] = true
	}
	diff, err := engine.ParseUnifiedDiff(req.UnifiedDiff)
	if err != nil {
		return types.Scorecard{}, types.APIError{Code: "INVALID_REQUEST", Message: err.Error(), Status: http.StatusUnprocessableEntity}
	}
	if len(diff.Files) == 0 {
		return types.Scorecard{}, invalid("diff has no changed files")
	}
	violations, err := engine.EvaluateRules(c, diff, config.MaxViolations())
	if err != nil {
		return types.Scorecard{}, types.APIError{Code: "INVALID_REQUEST", Message: err.Error(), Status: http.StatusUnprocessableEntity}
	}
	astViolations, err := engine.AnalyzeGoFiles(c, req.Files)
	if err != nil {
		return types.Scorecard{}, types.APIError{Code: "INVALID_REQUEST", Message: err.Error(), Status: http.StatusUnprocessableEntity}
	}
	seen := map[string]bool{}
	for _, v := range violations {
		seen[fmt.Sprintf("%s|%s|%d", v.RuleID, v.File, v.Line)] = true
	}
	for _, v := range astViolations {
		key := fmt.Sprintf("%s|%s|%d", v.RuleID, v.File, v.Line)
		if !seen[key] {
			violations = append(violations, v)
			seen[key] = true
		}
	}
	if len(violations) > config.MaxViolations() {
		violations = violations[:config.MaxViolations()]
		violations[len(violations)-1] = types.Violation{RuleID: "VIOLATION_CAP", Severity: "CRITICAL", File: "", Message: "violation cap reached; verification failed closed"}
	}
	critical, warnings := 0, 0
	for _, v := range violations {
		if v.Severity == "CRITICAL" {
			critical++
		} else {
			warnings++
		}
	}
	verdict := "PASS"
	if critical > 0 {
		verdict = "FAIL"
	}
	hash := sha256.Sum256([]byte(req.UnifiedDiff))
	evidence := req.ACEvidence
	if evidence == nil {
		evidence = []types.ACEvidence{}
	}
	return types.Scorecard{
		IssueKey: c.IssueKey, Verdict: verdict, ContractHash: c.ContractHash,
		CommitSHA: req.CommitSHA, PRURL: req.PRURL, DiffHash: hex.EncodeToString(hash[:]),
		Engine: "go-verifier", RulesEvaluated: len(c.Guardrails), CriticalFailures: critical,
		Warnings: warnings, Violations: violations, ACEvidence: evidence,
		VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}, nil
}
