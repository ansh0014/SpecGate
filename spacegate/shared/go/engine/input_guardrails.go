package engine

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/specgate/specgate/shared/go/types"
)

const policyTamperedRuleID = "POLICY_TAMPERED"

type activeException struct {
	ruleID  string
	matcher *regexp.Regexp
}

type InputGuardrailResult struct {
	PolicyModified   bool
	ActiveExceptions []activeException
	Violations       []types.Violation
}

// RunInputGuardrails executes Stage 1 fast fail-fast checks before code content/AST scanning:
// active exception compilation, .specgate/** tamper detection, ALLOWED_DIRS, and FORBID_PATH.
func RunInputGuardrails(contract types.ContextContract, diff ParsedDiff, now time.Time) (InputGuardrailResult, error) {
	exceptions, err := compileActiveExceptions(contract.Exceptions, now)
	if err != nil {
		return InputGuardrailResult{}, err
	}

	result := InputGuardrailResult{
		ActiveExceptions: exceptions,
		Violations:       []types.Violation{},
	}

	// 1. Policy tamper check (.specgate/**)
	for _, file := range diff.Files {
		if file == ".specgate" || strings.HasPrefix(file, ".specgate/") {
			result.PolicyModified = true
			if !isWaived(exceptions, policyTamperedRuleID, file) {
				result.Violations = append(result.Violations, types.Violation{
					RuleID:   policyTamperedRuleID,
					Severity: "CRITICAL",
					File:     file,
					Message:  "protected .specgate/ policy file modified; requires CODEOWNERS approval or active exception",
				})
			}
		}
	}

	// 2. Path boundary guardrails (ALLOWED_DIRS, FORBID_PATH)
	for _, rule := range contract.Guardrails {
		if err := validateRuleMetadata(rule); err != nil {
			return InputGuardrailResult{}, err
		}

		switch rule.Type {
		case "ALLOWED_DIRS":
			patterns := strings.Split(rule.Pattern, ",")
			matchers := make([]*regexp.Regexp, 0, len(patterns))
			for _, pattern := range patterns {
				matcher, err := glob(pattern)
				if err != nil {
					return InputGuardrailResult{}, fmt.Errorf("rule %s: %w", rule.ID, err)
				}
				matchers = append(matchers, matcher)
			}
			for _, file := range diff.Files {
				if isWaived(exceptions, rule.ID, file) {
					continue
				}
				if !matchesAny(matchers, file) {
					result.Violations = append(result.Violations, types.Violation{
						RuleID:   rule.ID,
						Severity: rule.Severity,
						File:     file,
						Message:  "file is outside allowed directories",
					})
				}
			}

		case "FORBID_PATH":
			matcher, err := glob(rule.Pattern)
			if err != nil {
				return InputGuardrailResult{}, fmt.Errorf("rule %s: %w", rule.ID, err)
			}
			for _, file := range diff.Files {
				if isWaived(exceptions, rule.ID, file) {
					continue
				}
				if matcher.MatchString(file) {
					result.Violations = append(result.Violations, types.Violation{
						RuleID:   rule.ID,
						Severity: rule.Severity,
						File:     file,
						Message:  "forbidden path modified: " + rule.Pattern,
					})
				}
			}
		}
	}

	return result, nil
}

func validateRuleMetadata(rule types.GuardrailRule) error {
	if rule.ID == "" || rule.Pattern == "" || (rule.Severity != "CRITICAL" && rule.Severity != "WARNING") {
		return fmt.Errorf("invalid guardrail %q", rule.ID)
	}
	switch rule.Type {
	case "FORBID_IMPORT", "FORBID_PATTERN", "FORBID_CONFIG", "FORBID_PATH", "REQUIRE_PATH", "REQUIRE_TEST", "ALLOWED_DIRS":
		return nil
	default:
		return fmt.Errorf("rule %s: unsupported type %q", rule.ID, rule.Type)
	}
}

func compileActiveExceptions(exceptions []types.PolicyException, now time.Time) ([]activeException, error) {
	active := make([]activeException, 0, len(exceptions))
	for _, exc := range exceptions {
		if exc.RuleID == "" || exc.PathGlob == "" || exc.ExpiresAt == "" {
			return nil, fmt.Errorf("invalid exception %q", exc.ID)
		}
		expiresAt, err := time.Parse(time.RFC3339Nano, exc.ExpiresAt)
		if err != nil {
			return nil, fmt.Errorf("exception %q: invalid expiresAt: %w", exc.ID, err)
		}
		if !expiresAt.After(now) {
			continue
		}
		matcher, err := glob(exc.PathGlob)
		if err != nil {
			return nil, fmt.Errorf("exception %q: %w", exc.ID, err)
		}
		active = append(active, activeException{ruleID: exc.RuleID, matcher: matcher})
	}
	return active, nil
}

func isWaived(exceptions []activeException, ruleID, file string) bool {
	for _, exc := range exceptions {
		if exc.ruleID == ruleID && (file == "" || exc.matcher.MatchString(file)) {
			return true
		}
	}
	return false
}

func matchesAny(matchers []*regexp.Regexp, value string) bool {
	for _, matcher := range matchers {
		if matcher.MatchString(value) {
			return true
		}
	}
	return false
}

func glob(pattern string) (*regexp.Regexp, error) {
	pattern = strings.TrimSpace(strings.ReplaceAll(pattern, `\`, `/`))
	if pattern == "" {
		return nil, fmt.Errorf("empty glob")
	}
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(pattern); i++ {
		switch pattern[i] {
		case '*':
			if i+1 < len(pattern) && pattern[i+1] == '*' {
				i++
				if i+1 < len(pattern) && pattern[i+1] == '/' {
					i++
					b.WriteString("(?:.*/)?")
				} else {
					b.WriteString(".*")
				}
			} else {
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteString("[^/]")
		case '[':
			end := strings.IndexByte(pattern[i+1:], ']')
			if end < 0 {
				return nil, fmt.Errorf("unclosed character class in glob %q", pattern)
			}
			end += i + 2
			b.WriteString(pattern[i:end])
			i = end - 1
		case ']':
			return nil, fmt.Errorf("unexpected ] in glob %q", pattern)
		default:
			if strings.ContainsRune(`.+(){}^$|\`, rune(pattern[i])) {
				b.WriteByte('\\')
			}
			b.WriteByte(pattern[i])
		}
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}
