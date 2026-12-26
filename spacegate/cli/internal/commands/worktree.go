package commands

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/specgate/specgate/cli/internal/git"
	"github.com/specgate/specgate/cli/internal/localdb"
	"github.com/specgate/specgate/cli/internal/policy"
)

func RunWorktree(ctx context.Context, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: specgate worktree <start|list|clean> [flags]")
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
		allowedDirs := fs.String("allowed-dirs", "", "optional comma-separated allowed directories")
		if err := fs.Parse(args[1:]); err != nil || *branch == "" {
			fmt.Fprintln(os.Stderr, "usage: specgate worktree start --branch <name> [--base main] [--dir <path>] [--allowed-dirs <dirs>]")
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
		contractHash := ""
		if contract, err := policy.LoadFromRef(ctx, repoRoot, filepath.Base(repoRoot), *baseRef); err == nil {
			contractHash = contract.ContractHash
		}
		if store, err := localdb.Open(ctx, localdb.DefaultPath(repoRoot)); err == nil {
			_ = store.SaveWorktreeTask(ctx, *branch, target, contractHash, *allowedDirs)
			_ = store.Close()
		}
		fmt.Fprintf(os.Stdout, "Worktree ready: %s (branch %s)\n", target, *branch)
		return 0

	case "list":
		store, err := localdb.Open(ctx, localdb.DefaultPath(repoRoot))
		if err != nil {
			fmt.Fprintf(os.Stderr, "error opening localdb: %v\n", err)
			return 3
		}
		defer func() { _ = store.Close() }()
		tasks, err := store.ListWorktreeTasks(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error listing worktrees: %v\n", err)
			return 3
		}
		if len(tasks) == 0 {
			fmt.Fprintln(os.Stdout, "No tracked SpecGate worktrees.")
			return 0
		}
		for _, task := range tasks {
			fmt.Fprintf(os.Stdout, "%s\t%s\t%s\n", task.BranchName, task.WorktreePath, task.AllowedDirs)
		}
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
		if store, err := localdb.Open(ctx, localdb.DefaultPath(repoRoot)); err == nil {
			_ = store.DeleteWorktreeTaskByPath(ctx, *dir)
			_ = store.Close()
		}
		fmt.Fprintf(os.Stdout, "Removed worktree: %s\n", *dir)
		return 0

	default:
		fmt.Fprintf(os.Stderr, "unknown worktree subcommand %q\n", args[0])
		return 2
	}
}
