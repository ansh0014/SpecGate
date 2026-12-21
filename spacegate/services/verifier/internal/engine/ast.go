package engine

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/specgate/specgate/services/verifier/internal/types"
)

func AnalyzeGoFiles(contract types.ContextContract, files map[string]string) ([]types.Violation, error) {
	violations := []types.Violation{}
	for file, source := range files {
		if !strings.HasSuffix(file, ".go") {
			continue
		}
		if filepath.IsAbs(file) || strings.Contains(file, "..") {
			return nil, fmt.Errorf("invalid full-file path %q", file)
		}
		set := token.NewFileSet()
		parsed, err := parser.ParseFile(set, file, source, parser.AllErrors)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		for _, rule := range contract.Guardrails {
			if rule.Type == "FORBID_IMPORT" {
				for _, imp := range parsed.Imports {
					module, _ := strconv.Unquote(imp.Path.Value)
					if moduleMatches(rule.Pattern, module) {
						violations = append(violations, types.Violation{RuleID: rule.ID, Severity: rule.Severity, File: file, Line: set.Position(imp.Pos()).Line, Message: "forbidden Go import: " + module})
					}
				}
			}
			if rule.Type == "FORBID_PATTERN" {
				re, err := regexp.Compile(rule.Pattern)
				if err != nil {
					return nil, fmt.Errorf("rule %s: %w", rule.ID, err)
				}
				ast.Inspect(parsed, func(node ast.Node) bool {
					call, ok := node.(*ast.CallExpr)
					if !ok {
						return true
					}
					name := ""
					switch fn := call.Fun.(type) {
					case *ast.Ident:
						name = fn.Name
					case *ast.SelectorExpr:
						if root, ok := fn.X.(*ast.Ident); ok {
							name = root.Name + "." + fn.Sel.Name
						}
					}
					if name != "" && re.MatchString(name) {
						violations = append(violations, types.Violation{RuleID: rule.ID, Severity: rule.Severity, File: file, Line: set.Position(call.Pos()).Line, Message: "forbidden Go call: " + name})
					}
					return true
				})
			}
		}
	}
	return violations, nil
}
