package commands

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/specgate/specgate/cli/internal/git"
	"github.com/specgate/specgate/cli/internal/localdb"
)

const localGitignore = `local.db
local.db-wal
local.db-shm
`

const starterRules = `# SpecGate Repository Guardrails
# Format: RULE_TYPE[CRITICAL|WARNING]: pattern

FORBID_PATTERN[CRITICAL]: (TODO|FIXME|REPLACE_WITH_)
FORBID_CONFIG[CRITICAL]: (password|secret|api_key)\s*=\s*[^$\s]+
REQUIRE_TEST[WARNING]: **/*_test.go

# Acceptance Criteria
AC: All changed modules pass deterministic SpecGate verification
`

const prePushHook = `#!/usr/bin/env sh
set -e
specgate verify --base origin/main
`

func RunInit(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	installHook := fs.Bool("hook", false, "install .git/hooks/pre-push verification hook")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 3
	}
	root, err := git.RepoRoot(ctx, cwd)
	if err != nil {
		root = cwd
	}

	specDir := filepath.Join(root, ".specgate")
	if err := os.MkdirAll(specDir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 3
	}

	rulesPath := filepath.Join(specDir, "rules.md")
	if _, err := os.Stat(rulesPath); os.IsNotExist(err) {
		if err := os.WriteFile(rulesPath, []byte(starterRules), 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 3
		}
		fmt.Fprintf(os.Stdout, "Created %s\n", rulesPath)
	}

	excPath := filepath.Join(specDir, "exceptions.json")
	if _, err := os.Stat(excPath); os.IsNotExist(err) {
		if err := os.WriteFile(excPath, []byte("[]\n"), 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 3
		}
		fmt.Fprintf(os.Stdout, "Created %s\n", excPath)
	}

	ignorePath := filepath.Join(specDir, ".gitignore")
	if _, err := os.Stat(ignorePath); os.IsNotExist(err) {
		if err := os.WriteFile(ignorePath, []byte(localGitignore), 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 3
		}
		fmt.Fprintf(os.Stdout, "Created %s\n", ignorePath)
	}

	dbPath := localdb.DefaultPath(root)
	store, err := localdb.Open(ctx, dbPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error initializing localdb: %v\n", err)
		return 3
	}
	if err := store.Close(); err != nil {
		fmt.Fprintf(os.Stderr, "error closing localdb: %v\n", err)
		return 3
	}
	fmt.Fprintf(os.Stdout, "Initialized %s\n", dbPath)

	if *installHook {
		hookPath := filepath.Join(root, ".git", "hooks", "pre-push")
		if err := os.WriteFile(hookPath, []byte(prePushHook), 0o755); err != nil {
			fmt.Fprintf(os.Stderr, "error installing hook: %v\n", err)
			return 3
		}
		fmt.Fprintf(os.Stdout, "Installed pre-push hook at %s\n", hookPath)
	}

	return 0
}
