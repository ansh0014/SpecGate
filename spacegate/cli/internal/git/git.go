package git

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os/exec"
	"strings"
)

// Run executes a git command inside dir and returns trimmed stdout.
func Run(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(stdout.String()), nil
}

func RepoRoot(ctx context.Context, dir string) (string, error) {
	return Run(ctx, dir, "rev-parse", "--show-toplevel")
}

func ResolveRef(ctx context.Context, dir, ref string) (string, error) {
	return Run(ctx, dir, "rev-parse", ref)
}

func Diff(ctx context.Context, dir, baseRef string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", "diff", baseRef+"...HEAD")
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git diff %s...HEAD: %w (%s)", baseRef, err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

func ReadFileAtRef(ctx context.Context, dir, ref, relPath string) (string, error) {
	return Run(ctx, dir, "show", fmt.Sprintf("%s:%s", ref, relPath))
}

func PolicyTreeHash(ctx context.Context, dir, ref string) string {
	out, err := Run(ctx, dir, "ls-tree", "-r", ref, "--", ".specgate")
	if err != nil || out == "" {
		sum := sha256.Sum256([]byte("empty-policy-tree"))
		return hex.EncodeToString(sum[:])
	}
	sum := sha256.Sum256([]byte(out))
	return hex.EncodeToString(sum[:])
}

func WorktreeAdd(ctx context.Context, dir, branch, targetPath, baseRef string) error {
	_, err := Run(ctx, dir, "worktree", "add", "-b", branch, targetPath, baseRef)
	return err
}

func WorktreeRemove(ctx context.Context, dir, targetPath string) error {
	_, err := Run(ctx, dir, "worktree", "remove", "--force", targetPath)
	return err
}
