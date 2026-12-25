package engine

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/specgate/specgate/shared/go/types"
)

var importSpec = regexp.MustCompile(`(?:\bfrom\s*|\bimport\s*\(|\brequire\s*\(|\bimport\s+|^\s*)["']([^"']+)["']`)

// RunOutputGuardrails executes Stage 2 code evaluators concurrently (imports/patterns,
// config rules, required paths/tests, and scoped Go AST) and applies Stage 3 deterministic
// sorting, waiver filtering, deduplication, and fail-closed violation capping.
func RunOutputGuardrails(
	ctx context.Context,
	contract types.ContextContract,
	diff ParsedDiff,
	files map[string]string,
	inputResult InputGuardrailResult,
	maxViolations int,
) ([]types.Violation, error) {
	if maxViolations < 1 {
		return nil, fmt.Errorf("violation cap must be positive")
	}

	workerCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	type workerOutcome struct {
		violations []types.Violation
		err        error
	}

	outcomes := make([]workerOutcome, 4)
	var wg sync.WaitGroup
	wg.Add(4)

	// Worker 0: Import & pattern guardrails on added lines
	go func() {
		defer wg.Done()
		v, err := evalImportAndPatternRules(workerCtx, contract.Guardrails, diff, inputResult.ActiveExceptions)
		if err != nil {
			cancel()
		}
		outcomes[0] = workerOutcome{violations: v, err: err}
	}()

	// Worker 1: Config guardrails on config files
	go func() {
		defer wg.Done()
		v, err := evalConfigRules(workerCtx, contract.Guardrails, diff, inputResult.ActiveExceptions)
		if err != nil {
			cancel()
		}
		outcomes[1] = workerOutcome{violations: v, err: err}
	}()

	// Worker 2: Required path & test guardrails
	go func() {
		defer wg.Done()
		v, err := evalRequiredPathRules(workerCtx, contract.Guardrails, diff, inputResult.ActiveExceptions)
		if err != nil {
			cancel()
		}
		outcomes[2] = workerOutcome{violations: v, err: err}
	}()

	// Worker 3: Scoped Go AST analyzer (changed lines only)
	go func() {
		defer wg.Done()
		v, err := AnalyzeGoFiles(workerCtx, contract, files, buildChangedLineIndex(diff), inputResult.ActiveExceptions)
		if err != nil {
			cancel()
		}
		outcomes[3] = workerOutcome{violations: v, err: err}
	}()

	wg.Wait()

	for _, outcome := range outcomes {
		if outcome.err != nil {
			return nil, outcome.err
		}
	}

	// Stage 3: Deterministic merge, sort, deduplicate, and fail-closed cap
	combined := make([]types.Violation, 0, len(inputResult.Violations))
	combined = append(combined, inputResult.Violations...)
	for _, outcome := range outcomes {
		combined = append(combined, outcome.violations...)
	}

	return finalizeViolations(combined, maxViolations), nil
}

func evalImportAndPatternRules(
	ctx context.Context,
	rules []types.GuardrailRule,
	diff ParsedDiff,
	exceptions []activeException,
) ([]types.Violation, error) {
	imports := importedModules(diff.NewLines)
	violations := []types.Violation{}

	for _, rule := range rules {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		switch rule.Type {
		case "FORBID_IMPORT":
			for _, module := range imports {
				if isWaived(exceptions, rule.ID, module.File) {
					continue
				}
				if moduleMatches(rule.Pattern, module.Text) {
					violations = append(violations, types.Violation{
						RuleID:   rule.ID,
						Severity: rule.Severity,
						File:     module.File,
						Line:     module.Line,
						Message:  "forbidden import: " + module.Text,
					})
				}
			}
		case "FORBID_PATTERN":
			re, err := regexp.Compile(rule.Pattern)
			if err != nil {
				return nil, fmt.Errorf("rule %s: invalid regex: %w", rule.ID, err)
			}
			for _, line := range diff.AddedLines {
				if isWaived(exceptions, rule.ID, line.File) {
					continue
				}
				if re.MatchString(line.Text) {
					violations = append(violations, types.Violation{
						RuleID:   rule.ID,
						Severity: rule.Severity,
						File:     line.File,
						Line:     line.Line,
						Message:  "forbidden pattern matched rule " + rule.ID,
					})
				}
			}
		}
	}
	return violations, nil
}

func evalConfigRules(
	ctx context.Context,
	rules []types.GuardrailRule,
	diff ParsedDiff,
	exceptions []activeException,
) ([]types.Violation, error) {
	violations := []types.Violation{}
	for _, rule := range rules {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if rule.Type != "FORBID_CONFIG" {
			continue
		}
		re, err := regexp.Compile(rule.Pattern)
		if err != nil {
			return nil, fmt.Errorf("rule %s: invalid regex: %w", rule.ID, err)
		}
		for _, line := range diff.AddedLines {
			if !isConfigFile(line.File) || isWaived(exceptions, rule.ID, line.File) {
				continue
			}
			if re.MatchString(line.Text) {
				violations = append(violations, types.Violation{
					RuleID:   rule.ID,
					Severity: rule.Severity,
					File:     line.File,
					Line:     line.Line,
					Message:  "forbidden config pattern matched rule " + rule.ID,
				})
			}
		}
	}
	return violations, nil
}

func evalRequiredPathRules(
	ctx context.Context,
	rules []types.GuardrailRule,
	diff ParsedDiff,
	exceptions []activeException,
) ([]types.Violation, error) {
	deleted := make(map[string]bool, len(diff.DeletedFiles))
	for _, file := range diff.DeletedFiles {
		deleted[file] = true
	}

	violations := []types.Violation{}
	for _, rule := range rules {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if rule.Type != "REQUIRE_PATH" && rule.Type != "REQUIRE_TEST" {
			continue
		}
		if isWaived(exceptions, rule.ID, "") {
			continue
		}
		matcher, err := glob(rule.Pattern)
		if err != nil {
			return nil, fmt.Errorf("rule %s: %w", rule.ID, err)
		}
		found := false
		for _, file := range diff.Files {
			if !deleted[file] && matcher.MatchString(file) {
				found = true
				break
			}
		}
		if !found {
			violations = append(violations, types.Violation{
				RuleID:   rule.ID,
				Severity: rule.Severity,
				File:     "",
				Message:  "required path missing: " + rule.Pattern,
			})
		}
	}
	return violations, nil
}

func finalizeViolations(raw []types.Violation, maxViolations int) []types.Violation {
	sort.Slice(raw, func(i, j int) bool {
		if raw[i].File != raw[j].File {
			return raw[i].File < raw[j].File
		}
		if raw[i].Line != raw[j].Line {
			return raw[i].Line < raw[j].Line
		}
		if raw[i].RuleID != raw[j].RuleID {
			return raw[i].RuleID < raw[j].RuleID
		}
		return raw[i].Message < raw[j].Message
	})

	deduped := make([]types.Violation, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, v := range raw {
		key := fmt.Sprintf("%s|%s|%d", v.RuleID, v.File, v.Line)
		if seen[key] {
			continue
		}
		seen[key] = true
		deduped = append(deduped, v)
	}

	if len(deduped) > maxViolations {
		deduped = deduped[:maxViolations]
		deduped[maxViolations-1] = types.Violation{
			RuleID:   "VIOLATION_CAP",
			Severity: "CRITICAL",
			File:     "",
			Message:  "violation cap reached; verification failed closed",
		}
	}
	return deduped
}

func buildChangedLineIndex(diff ParsedDiff) map[string]map[int]bool {
	index := make(map[string]map[int]bool)
	for _, added := range diff.AddedLines {
		if index[added.File] == nil {
			index[added.File] = make(map[int]bool)
		}
		index[added.File][added.Line] = true
	}
	return index
}

func isConfigFile(file string) bool {
	base := strings.ToLower(path.Base(file))
	if strings.HasPrefix(base, ".env") || strings.HasPrefix(base, "config") {
		return true
	}
	switch path.Ext(base) {
	case ".yaml", ".yml", ".json", ".toml", ".ini":
		return true
	}
	return false
}

func importedModules(lines []SourceLine) []SourceLine {
	modules := []SourceLine{}
	inBlock := false
	lastFile := ""
	lastLine := -2
	for _, line := range lines {
		if line.File != lastFile || line.Line != lastLine+1 {
			inBlock = false
		}
		lastFile, lastLine = line.File, line.Line
		trimmed := strings.TrimSpace(line.Text)
		if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "import (") {
			inBlock = true
			continue
		}
		if inBlock && trimmed == ")" {
			inBlock = false
			continue
		}
		if inBlock && (strings.HasPrefix(trimmed, `"`) || strings.HasPrefix(trimmed, "'")) {
			if m := importSpec.FindStringSubmatch(trimmed); m != nil && line.Added {
				modules = append(modules, SourceLine{File: line.File, Line: line.Line, Text: m[1], Added: true})
			}
			continue
		}
		if !(strings.Contains(trimmed, "import") || strings.Contains(trimmed, "from") || strings.Contains(trimmed, "require(")) {
			continue
		}
		if m := importSpec.FindStringSubmatch(trimmed); m != nil && line.Added {
			modules = append(modules, SourceLine{File: line.File, Line: line.Line, Text: m[1], Added: true})
		}
	}
	return modules
}

func moduleMatches(pattern, module string) bool {
	return module == pattern || strings.HasPrefix(module, strings.TrimSuffix(pattern, "/")+"/")
}
