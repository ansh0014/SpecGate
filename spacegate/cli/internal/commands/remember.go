package commands

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/specgate/specgate/cli/internal/git"
	"github.com/specgate/specgate/cli/internal/localdb"
)

func RunRemember(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("remember", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	title := fs.String("title", "", "short lesson title")
	appliesTo := fs.String("applies-to", "**", "path glob this lesson applies to")
	searchQuery := fs.String("search", "", "search local FTS5 lessons instead of adding")
	asJSON := fs.Bool("json", false, "output results as JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 3
	}
	repoRoot, err := git.RepoRoot(ctx, cwd)
	if err != nil {
		repoRoot = cwd
	}

	store, err := localdb.Open(ctx, filepath.Join(repoRoot, ".specgate", "local.db"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "error opening localdb: %v\n", err)
		return 3
	}
	defer func() { _ = store.Close() }()

	if strings.TrimSpace(*searchQuery) != "" {
		matches, err := store.SearchLessons(ctx, *searchQuery, 10)
		if err != nil {
			fmt.Fprintf(os.Stderr, "search error: %v\n", err)
			return 3
		}
		if *asJSON {
			_ = json.NewEncoder(os.Stdout).Encode(matches)
			return 0
		}
		for _, item := range matches {
			fmt.Fprintf(os.Stdout, "[%s] (%s) %s — %s\n", item.ID, item.AppliesTo, item.Title, item.Content)
		}
		return 0
	}

	content := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if content == "" {
		fmt.Fprintln(os.Stderr, "usage: specgate remember [--title <t>] [--applies-to <glob>] <lesson text>")
		fmt.Fprintln(os.Stderr, "       specgate remember --search <query>")
		return 2
	}
	lessonTitle := strings.TrimSpace(*title)
	if lessonTitle == "" {
		lessonTitle = content
		if len(lessonTitle) > 60 {
			lessonTitle = lessonTitle[:60]
		}
	}

	sum := sha256.Sum256([]byte(*appliesTo + "|" + lessonTitle + "|" + content))
	lesson := localdb.LocalLesson{
		ID:        hex.EncodeToString(sum[:])[:12],
		AppliesTo: *appliesTo,
		Title:     lessonTitle,
		Content:   content,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}

	if err := store.AddLesson(ctx, lesson); err != nil {
		fmt.Fprintf(os.Stderr, "error saving lesson: %v\n", err)
		return 3
	}
	if err := store.EnqueueSync(ctx, "lesson", lesson); err != nil {
		fmt.Fprintf(os.Stderr, "error queuing sync: %v\n", err)
		return 3
	}

	fmt.Fprintf(os.Stdout, "Saved lesson %s (queued for sync)\n", lesson.ID)
	return 0
}
