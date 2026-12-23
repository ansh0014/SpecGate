package engine

import (
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/specgate/specgate/shared/go/types"
)

var importSpec = regexp.MustCompile(`(?:\bfrom\s*|\bimport\s*\(|\brequire\s*\(|\bimport\s+|^\s*)["']([^"']+)["']`)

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

func configFile(file string) bool {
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
	block := false
	lastFile := ""
	lastLine := -2
	for _, line := range lines {
		if line.File != lastFile || line.Line != lastLine+1 {
			block = false
		}
		lastFile, lastLine = line.File, line.Line
		trimmed := strings.TrimSpace(line.Text)
		if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "import (") {
			block = true
			continue
		}
		if block && trimmed == ")" {
			block = false
			continue
		}
		if block && (strings.HasPrefix(trimmed, `"`) || strings.HasPrefix(trimmed, "'")) {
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

type activeException struct {
	ruleID  string
	matcher *regexp.Regexp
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

func EvaluateRules(contract types.ContextContract, diff ParsedDiff, cap int) ([]types.Violation, error) {
	if cap < 1 {
		return nil, fmt.Errorf("violation cap must be positive")
	}
	activeExceptions, err := compileActiveExceptions(contract.Exceptions, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	violations := []types.Violation{}
	imports := importedModules(diff.NewLines)
	deleted := map[string]bool{}
	for _, file := range diff.DeletedFiles {
		deleted[file] = true
	}
	add := func(rule types.GuardrailRule, file string, line int, message string) bool {
		if isWaived(activeExceptions, rule.ID, file) {
			return true
		}
		if len(violations) >= cap {
			violations[cap-1] = types.Violation{RuleID: "VIOLATION_CAP", Severity: "CRITICAL", File: "", Message: "violation cap reached; verification failed closed"}
			return false
		}
		violations = append(violations, types.Violation{RuleID: rule.ID, Severity: rule.Severity, File: file, Line: line, Message: message})
		return true
	}
	for _, rule := range contract.Guardrails {
		if rule.ID == "" || rule.Pattern == "" || (rule.Severity != "CRITICAL" && rule.Severity != "WARNING") {
			return nil, fmt.Errorf("invalid guardrail %q", rule.ID)
		}
		switch rule.Type {
		case "FORBID_IMPORT":
			for _, module := range imports {
				if moduleMatches(rule.Pattern, module.Text) && !add(rule, module.File, module.Line, "forbidden import: "+module.Text) {
					return violations, nil
				}
			}
		case "FORBID_PATTERN", "FORBID_CONFIG":
			re, err := regexp.Compile(rule.Pattern)
			if err != nil {
				return nil, fmt.Errorf("rule %s: invalid regex: %w", rule.ID, err)
			}
			for _, line := range diff.AddedLines {
				if rule.Type == "FORBID_CONFIG" && !configFile(line.File) {
					continue
				}
				if re.MatchString(line.Text) && !add(rule, line.File, line.Line, "forbidden pattern: "+rule.Pattern) {
					return violations, nil
				}
			}
		case "FORBID_PATH":
			re, err := glob(rule.Pattern)
			if err != nil {
				return nil, fmt.Errorf("rule %s: %w", rule.ID, err)
			}
			for _, file := range diff.Files {
				if re.MatchString(file) && !add(rule, file, 0, "forbidden path modified: "+rule.Pattern) {
					return violations, nil
				}
			}
		case "REQUIRE_PATH", "REQUIRE_TEST":
			re, err := glob(rule.Pattern)
			if err != nil {
				return nil, fmt.Errorf("rule %s: %w", rule.ID, err)
			}
			found := false
			for _, file := range diff.Files {
				if !deleted[file] && re.MatchString(file) {
					found = true
					break
				}
			}
			if !found && !add(rule, "", 0, "required path missing: "+rule.Pattern) {
				return violations, nil
			}
		case "ALLOWED_DIRS":
			patterns := strings.Split(rule.Pattern, ",")
			matchers := make([]*regexp.Regexp, 0, len(patterns))
			for _, pattern := range patterns {
				re, err := glob(pattern)
				if err != nil {
					return nil, fmt.Errorf("rule %s: %w", rule.ID, err)
				}
				matchers = append(matchers, re)
			}
			for _, file := range diff.Files {
				allowed := false
				for _, re := range matchers {
					if re.MatchString(file) {
						allowed = true
						break
					}
				}
				if !allowed && !add(rule, file, 0, "file is outside allowed directories") {
					return violations, nil
				}
			}
		default:
			return nil, fmt.Errorf("rule %s: unsupported type %q", rule.ID, rule.Type)
		}
	}
	return violations, nil
}
