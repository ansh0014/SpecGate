package commands

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/specgate/specgate/cli/internal/git"
)

func RunWorktree(ctx context.Context, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: specgate worktree <start|clean> [flags]")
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

	switch args[0] {
	case "start":
		fs := flag.NewFlagSet("worktree start", flag.ContinueOnError)
		fs.SetOutput(os.Stderr)
		branch := fs.String("branch", "", "new branch name (e.g. agent/task-1)")
		baseRef := fs.String("base", "main", "base ref to branch from")
		dir := fs.String("dir", "", "target worktree directory")
		if err := fs.Parse(args[1:]); err != nil || *branch == "" {
			fmt.Fprintln(os.Stderr, "usage: specgate worktree start --branch <name> [--base main] [--dir <path>]")
			return 2
		}
		target := *dir
		if target == "" {
			target = filepath.Join(filepath.Dir(repoRoot), filepath.Base(repoRoot)+"-"+filepath.Base(*branch))
		}
		if err := git.WorktreeAdd(ctx, repoRoot, *branch, target, *baseRef); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 3
		}
		fmt.Fprintf(os.Stdout, "Worktree ready: %s (branch %s)\n", target, *branch)
		return 0

	case "clean":
		fs := flag.NewFlagSet("worktree clean", flag.ContinueOnError)
		fs.SetOutput(os.Stderr)
		dir := fs.String("dir", "", "worktree directory to remove")
		if err := fs.Parse(args[1:]); err != nil || *dir == "" {
			fmt.Fprintln(os.Stderr, "usage: specgate worktree clean --dir <path>")
			return 2
		}
		if err := git.WorktreeRemove(ctx, repoRoot, *dir); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 3
		}
		fmt.Fprintf(os.Stdout, "Removed worktree: %s\n", *dir)
		return 0

	default:
		fmt.Fprintf(os.Stderr, "unknown worktree subcommand %q\n", args[0])
		return 2
	}
}
