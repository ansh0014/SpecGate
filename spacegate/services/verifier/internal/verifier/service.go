package verifier

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/specgate/specgate/services/verifier/internal/engine"
	"github.com/specgate/specgate/shared/go/types"
)

const (
	defaultVerifyMode      = "AUTHORITATIVE"
	defaultVerifierVersion = "0.2.0"
	verifierEngineName     = "go-verifier"
	defaultMaxViolations   = 100
	maxAllowedViolations   = 1000
)

var (
	sha64Pattern    = regexp.MustCompile(`^[0-9a-f]{64}$`)
	treeHashPattern = regexp.MustCompile(`^[0-9a-f]{40,64}$`)
)

func Verify(request types.VerifyRequest) (types.Scorecard, error) {
	if err := validateVerifyRequest(request); err != nil {
		return types.Scorecard{}, err
	}

	diff, err := engine.ParseUnifiedDiff(request.UnifiedDiff)
	if err != nil {
		return types.Scorecard{}, types.APIError{Code: "INVALID_REQUEST", Message: err.Error(), Status: http.StatusUnprocessableEntity}
	}
	if len(diff.Files) == 0 {
		return types.Scorecard{}, badRequest("diff has no changed files")
	}

	maxViolations := loadMaxViolations()
	ruleViolations, err := engine.EvaluateRules(request.Contract, diff, maxViolations)
	if err != nil {
		return types.Scorecard{}, types.APIError{Code: "INVALID_REQUEST", Message: err.Error(), Status: http.StatusUnprocessableEntity}
	}
	astViolations, err := engine.AnalyzeGoFiles(request.Contract, request.Files)
	if err != nil {
		return types.Scorecard{}, types.APIError{Code: "INVALID_REQUEST", Message: err.Error(), Status: http.StatusUnprocessableEntity}
	}

	violations := mergeAndCapViolations(ruleViolations, astViolations, maxViolations)
	criticalCount, warningCount := countSeverities(violations)
	verdict := "PASS"
	if criticalCount > 0 {
		verdict = "FAIL"
	}

	return buildScorecard(request, diff, violations, criticalCount, warningCount, verdict), nil
}

func loadMaxViolations() int {
	parsed, err := strconv.Atoi(os.Getenv("MAX_VIOLATIONS"))
	if err != nil || parsed < 1 || parsed > maxAllowedViolations {
		return defaultMaxViolations
	}
	return parsed
}

func validateVerifyRequest(request types.VerifyRequest) error {
	contract := request.Contract
	if contract.RepositoryID == "" || request.BaseSHA == "" || request.HeadSHA == "" ||
		!sha64Pattern.MatchString(contract.ContractHash) ||
		!sha64Pattern.MatchString(contract.SourceFingerprint) ||
		!treeHashPattern.MatchString(contract.PolicyTreeHash) ||
		contract.PolicyRevision < 1 {
		return badRequest("repositoryId, baseSha, headSha, policyRevision, policyTreeHash, contractHash, and sourceFingerprint are required")
	}
	if _, err := time.Parse(time.RFC3339Nano, contract.CompiledAt); err != nil {
		return badRequest("compiledAt must be RFC3339")
	}
	if contract.Status != "READY" {
		return types.APIError{Code: "CONTRACT_NOT_READY", Message: "contract status is not READY", Status: http.StatusConflict}
	}
	if request.PRURL != "" {
		parsed, err := url.ParseRequestURI(request.PRURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return badRequest("prUrl must be an HTTP(S) URL")
		}
	}
	if request.UnifiedDiff == "" {
		return badRequest("unifiedDiff is required")
	}
	for _, rule := range contract.Guardrails {
		if rule.ID == "" || rule.Pattern == "" || rule.SourceRef == "" || rule.SourceTier < 1 || rule.SourceTier > 4 {
			return badRequest("guardrail fields, sourceTier, and sourceRef are invalid")
		}
	}
	return validateAcceptanceEvidence(contract.AcceptanceCriteria, request.ACEvidence)
}

func validateAcceptanceEvidence(criteria []types.AcceptanceCriterion, evidenceList []types.ACEvidence) error {
	knownCriteria := make(map[string]bool, len(criteria))
	for _, criterion := range criteria {
		if criterion.ID == "" || criterion.Description == "" || knownCriteria[criterion.ID] {
			return badRequest("acceptance criteria IDs and descriptions must be unique and nonempty")
		}
		knownCriteria[criterion.ID] = true
	}

	seenEvidence := make(map[string]bool, len(evidenceList))
	for _, evidence := range evidenceList {
		if !knownCriteria[evidence.CriterionID] || evidence.Evidence == "" || seenEvidence[evidence.CriterionID] {
			return badRequest(fmt.Sprintf("invalid or duplicate AC evidence for %q", evidence.CriterionID))
		}
		seenEvidence[evidence.CriterionID] = true
	}
	return nil
}

func mergeAndCapViolations(primary, secondary []types.Violation, maxViolations int) []types.Violation {
	merged := make([]types.Violation, 0, len(primary)+len(secondary))
	seen := make(map[string]bool, len(primary)+len(secondary))

	for _, violation := range append(primary, secondary...) {
		key := fmt.Sprintf("%s|%s|%d", violation.RuleID, violation.File, violation.Line)
		if seen[key] {
			continue
		}
		seen[key] = true
		merged = append(merged, violation)
	}

	if len(merged) > maxViolations {
		merged = merged[:maxViolations]
		merged[maxViolations-1] = types.Violation{
			RuleID:   "VIOLATION_CAP",
			Severity: "CRITICAL",
			File:     "",
			Message:  "violation cap reached; verification failed closed",
		}
	}
	return merged
}

func countSeverities(violations []types.Violation) (int, int) {
	criticalCount, warningCount := 0, 0
	for _, violation := range violations {
		if violation.Severity == "CRITICAL" {
			criticalCount++
		} else {
			warningCount++
		}
	}
	return criticalCount, warningCount
}

func hasPolicyModification(files []string) bool {
	for _, file := range files {
		if file == ".specgate" || strings.HasPrefix(file, ".specgate/") {
			return true
		}
	}
	return false
}

func buildScorecard(
	request types.VerifyRequest,
	diff engine.ParsedDiff,
	violations []types.Violation,
	criticalCount, warningCount int,
	verdict string,
) types.Scorecard {
	mode := request.Mode
	if mode == "" {
		mode = defaultVerifyMode
	}
	version := request.VerifierVersion
	if version == "" {
		version = defaultVerifierVersion
	}
	tenantID := request.TenantID
	if tenantID == "" {
		tenantID = request.Contract.TenantID
	}
	evidence := request.ACEvidence
	if evidence == nil {
		evidence = []types.ACEvidence{}
	}
	diffHash := sha256.Sum256([]byte(request.UnifiedDiff))

	return types.Scorecard{
		TenantID:         tenantID,
		RepositoryID:     request.Contract.RepositoryID,
		Verdict:          verdict,
		Mode:             mode,
		PolicyRevision:   request.Contract.PolicyRevision,
		PolicyTreeHash:   request.Contract.PolicyTreeHash,
		PolicyModified:   hasPolicyModification(diff.Files),
		ContractHash:     request.Contract.ContractHash,
		BaseSHA:          request.BaseSHA,
		HeadSHA:          request.HeadSHA,
		PRURL:            request.PRURL,
		DiffHash:         hex.EncodeToString(diffHash[:]),
		Engine:           verifierEngineName,
		VerifierVersion:  version,
		RulesEvaluated:   len(request.Contract.Guardrails),
		CriticalFailures: criticalCount,
		Warnings:         warningCount,
		Violations:       violations,
		ACEvidence:       evidence,
		VerifiedAt:       time.Now().UTC().Format(time.RFC3339Nano),
	}
}

func badRequest(message string) error {
	return types.APIError{Code: "INVALID_REQUEST", Message: message, Status: http.StatusBadRequest}
}
