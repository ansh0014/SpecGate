package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/specgate/specgate/cli/internal/commands"
	"github.com/specgate/specgate/cli/internal/git"
	"github.com/specgate/specgate/cli/internal/mcp"
)

var version = "0.2.0"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	os.Exit(dispatch(ctx, os.Args[1:]))
}

func dispatch(ctx context.Context, args []string) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		printUsage()
		return 0
	}

	switch args[0] {
	case "init":
		return commands.RunInit(ctx, args[1:])
	case "verify":
		return commands.RunVerify(ctx, version, args[1:])
	case "worktree":
		return commands.RunWorktree(ctx, args[1:])
	case "remember":
		return commands.RunRemember(ctx, args[1:])
	case "mcp":
		return runMCP(ctx)
	case "version":
		fmt.Fprintf(os.Stdout, "specgate %s\n", version)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", args[0])
		printUsage()
		return 2
	}
}

func runMCP(ctx context.Context) int {
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 3
	}
	root, err := git.RepoRoot(ctx, cwd)
	if err != nil {
		root = cwd
	}
	srv := mcp.NewServer(root, version)
	if err := srv.Serve(ctx, os.Stdin, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "mcp server error: %v\n", err)
		return 3
	}
	return 0
}

func printUsage() {
	fmt.Fprintln(os.Stderr, `specgate — Local Spec Compiler, MCP Server & Deterministic Verifier

Usage:
  specgate <command> [flags]

Commands:
  init       Initialize .specgate/ policy folder and local.db (use --hook for pre-push)
  verify     Deterministically verify git diff against .specgate/ rules
  mcp        Start local JSON-RPC 2.0 stdio MCP server (4 tools)
  worktree   Manage isolated agent worktrees (start | list | clean)
  remember   Save or search local FTS5 engineering lessons (.specgate/local.db)
  version    Print CLI version
  help       Show this help message`)
}
