package policy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/specgate/specgate/cli/internal/git"
	"github.com/specgate/specgate/shared/go/types"
)

const (
	RulesRelPath      = ".specgate/rules.md"
	ExceptionsRelPath = ".specgate/exceptions.json"
)

var (
	ruleDirectivePattern = regexp.MustCompile(`(?i)^(FORBID_IMPORT|FORBID_PATTERN|FORBID_CONFIG|FORBID_PATH|REQUIRE_PATH|REQUIRE_TEST|ALLOWED_DIRS)(?:\[(CRITICAL|WARNING)\])?:\s*(.+)$`)
	acDirectivePattern   = regexp.MustCompile(`(?i)^(?:AC|ACCEPTANCE):\s*(.+)$`)
)

// LoadFromRef loads .specgate/rules.md and optional .specgate/exceptions.json
// from a trusted Git ref (e.g. origin/main) and falls back to the local working tree
// only when baseRef is empty.
func LoadFromRef(ctx context.Context, repoRoot, repoID, baseRef string) (types.ContextContract, error) {
	var rulesText string
	var exceptionsJSON string
	var policyTreeHash string

	if baseRef != "" {
		var err error
		rulesText, err = git.ReadFileAtRef(ctx, repoRoot, baseRef, RulesRelPath)
		if err != nil {
			// Fall back to working tree if baseRef doesn't have .specgate yet
			rulesText, err = readOptionalFile(filepath.Join(repoRoot, RulesRelPath))
			if err != nil {
				return types.ContextContract{}, err
			}
		}
		exceptionsJSON, _ = git.ReadFileAtRef(ctx, repoRoot, baseRef, ExceptionsRelPath)
		policyTreeHash = git.PolicyTreeHash(ctx, repoRoot, baseRef)
	} else {
		var err error
		rulesText, err = readOptionalFile(filepath.Join(repoRoot, RulesRelPath))
		if err != nil {
			return types.ContextContract{}, err
		}
		exceptionsJSON, _ = readOptionalFile(filepath.Join(repoRoot, ExceptionsRelPath))
		sum := sha256.Sum256([]byte(rulesText + "\n" + exceptionsJSON))
		policyTreeHash = hex.EncodeToString(sum[:])
	}

	if strings.TrimSpace(rulesText) == "" {
		return types.ContextContract{}, errors.New(".specgate/rules.md not found or empty; run 'specgate init'")
	}

	return CompileRules(repoID, RulesRelPath, policyTreeHash, rulesText, exceptionsJSON)
}

func CompileRules(repoID, sourceRef, policyTreeHash, rulesText, exceptionsJSON string) (types.ContextContract, error) {
	guardrails := []types.GuardrailRule{}
	criteria := []types.AcceptanceCriterion{}
	seenRules := map[string]bool{}
	seenAC := map[string]bool{}

	for _, rawLine := range strings.Split(strings.ReplaceAll(rulesText, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(rawLine), "- "))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		if m := ruleDirectivePattern.FindStringSubmatch(line); m != nil {
			ruleType := strings.ToUpper(m[1])
			severity := strings.ToUpper(m[2])
			if severity == "" {
				severity = "CRITICAL"
			}
			pattern := strings.TrimSpace(m[3])
			key := ruleType + ":" + pattern
			if seenRules[key] {
				continue
			}
			seenRules[key] = true
			idHash := sha256.Sum256([]byte(key))
			guardrails = append(guardrails, types.GuardrailRule{
				ID:         hex.EncodeToString(idHash[:])[:12],
				Type:       ruleType,
				Pattern:    pattern,
				Severity:   severity,
				SourceTier: 3,
				SourceRef:  sourceRef,
			})
			continue
		}

		if m := acDirectivePattern.FindStringSubmatch(line); m != nil {
			desc := strings.TrimSpace(m[1])
			if seenAC[desc] {
				continue
			}
			seenAC[desc] = true
			idHash := sha256.Sum256([]byte(desc))
			criteria = append(criteria, types.AcceptanceCriterion{
				ID:          hex.EncodeToString(idHash[:])[:12],
				Description: desc,
				SourceRef:   sourceRef,
			})
		}
	}

	var exceptions []types.PolicyException
	if strings.TrimSpace(exceptionsJSON) != "" {
		if err := json.Unmarshal([]byte(exceptionsJSON), &exceptions); err != nil {
			return types.ContextContract{}, err
		}
	}

	fpSum := sha256.Sum256([]byte(rulesText + "\n" + exceptionsJSON))
	canonicalBytes, err := json.Marshal(struct {
		RepositoryID string                      `json:"repositoryId"`
		Guardrails   []types.GuardrailRule       `json:"guardrails"`
		Criteria     []types.AcceptanceCriterion `json:"acceptanceCriteria"`
	}{RepositoryID: repoID, Guardrails: guardrails, Criteria: criteria})
	if err != nil {
		return types.ContextContract{}, err
	}
	contractSum := sha256.Sum256(canonicalBytes)

	return types.ContextContract{
		RepositoryID:       repoID,
		PolicyRevision:     1,
		PolicyTreeHash:     policyTreeHash,
		ContractHash:       hex.EncodeToString(contractSum[:]),
		SourceFingerprint:  hex.EncodeToString(fpSum[:]),
		Status:             "READY",
		Guardrails:         guardrails,
		Exceptions:         exceptions,
		AcceptanceCriteria: criteria,
		CompiledAt:         time.Now().UTC().Format(time.RFC3339),
	}, nil
}

func readOptionalFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	return string(data), nil
}
