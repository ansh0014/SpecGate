package engine

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/specgate/specgate/shared/go/types"
)

// AnalyzeGoFiles inspects full Go source files using go/parser and go/ast.
// When changedLines is provided for a file, only AST nodes on changed lines are reported
// so untouched legacy code does not cause false positives.
func AnalyzeGoFiles(
	ctx context.Context,
	contract types.ContextContract,
	files map[string]string,
	changedLines map[string]map[int]bool,
	exceptions []activeException,
) ([]types.Violation, error) {
	violations := []types.Violation{}

	for file, source := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !strings.HasSuffix(file, ".go") {
			continue
		}
		if filepath.IsAbs(file) || strings.Contains(file, "..") {
			return nil, fmt.Errorf("invalid full-file path %q", file)
		}

		fileSet := token.NewFileSet()
		parsed, err := parser.ParseFile(fileSet, file, source, parser.AllErrors)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}

		fileChanged := changedLines[file]

		for _, rule := range contract.Guardrails {
			if isWaived(exceptions, rule.ID, file) {
				continue
			}

			if rule.Type == "FORBID_IMPORT" {
				for _, imp := range parsed.Imports {
					lineNum := fileSet.Position(imp.Pos()).Line
					if len(fileChanged) > 0 && !fileChanged[lineNum] {
						continue
					}
					module, _ := strconv.Unquote(imp.Path.Value)
					if moduleMatches(rule.Pattern, module) {
						violations = append(violations, types.Violation{
							RuleID:   rule.ID,
							Severity: rule.Severity,
							File:     file,
							Line:     lineNum,
							Message:  "forbidden Go import: " + module,
						})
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
					lineNum := fileSet.Position(call.Pos()).Line
					if len(fileChanged) > 0 && !fileChanged[lineNum] {
						return true
					}
					name := formatCallExprName(call.Fun)
					if name != "" && re.MatchString(name) {
						violations = append(violations, types.Violation{
							RuleID:   rule.ID,
							Severity: rule.Severity,
							File:     file,
							Line:     lineNum,
							Message:  "forbidden Go call: " + name,
						})
					}
					return true
				})
			}
		}
	}

	return violations, nil
}

func formatCallExprName(expr ast.Expr) string {
	switch fn := expr.(type) {
	case *ast.Ident:
		return fn.Name
	case *ast.SelectorExpr:
		prefix := formatCallExprName(fn.X)
		if prefix == "" {
			return fn.Sel.Name
		}
		return prefix + "." + fn.Sel.Name
	default:
		return ""
	}
}
