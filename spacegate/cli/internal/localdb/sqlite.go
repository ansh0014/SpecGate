package localdb

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/specgate/specgate/shared/go/types"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

const (
	sqliteDriverName = "sqlite"
	defaultLimit     = 5
)

type LocalLesson struct {
	ID        string `json:"lessonId"`
	AppliesTo string `json:"appliesTo"`
	Title     string `json:"title"`
	Content   string `json:"content"`
	CreatedAt string `json:"createdAt"`
}

type WorktreeTask struct {
	BranchName   string `json:"branchName"`
	WorktreePath string `json:"worktreePath"`
	ContractHash string `json:"contractHash"`
	AllowedDirs  string `json:"allowedDirs"`
	CreatedAt    string `json:"createdAt"`
}

// DefaultPath returns the canonical local SQLite path inside a repository.
func DefaultPath(repoRoot string) string {
	return filepath.Join(repoRoot, ".specgate", "local.db")
}

type Store struct {
	db *sql.DB
}

// Open initializes .specgate/local.db in WAL mode and applies embedded SQL migrations.
func Open(ctx context.Context, dbPath string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return nil, err
	}

	db, err := sql.Open(sqliteDriverName, dbPath)
	if err != nil {
		return nil, err
	}
	// Single-writer SQLite connection avoids SQLITE_BUSY under concurrent goroutines.
	db.SetMaxOpenConns(1)

	pragmas := []string{
		"PRAGMA journal_mode = WAL;",
		"PRAGMA busy_timeout = 5000;",
		"PRAGMA foreign_keys = ON;",
	}
	for _, pragma := range pragmas {
		if _, err := db.ExecContext(ctx, pragma); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("sqlite pragma failed: %w", err)
		}
	}

	if err := applyMigrations(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

func applyMigrations(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			name       TEXT PRIMARY KEY,
			applied_at TEXT NOT NULL
		)`); err != nil {
		return fmt.Errorf("create schema_migrations failed: %w", err)
	}

	entries, err := migrationFS.ReadDir("migrations")
	if err != nil {
		return err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)

	for _, name := range names {
		var alreadyApplied int
		err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE name = ?`, name).Scan(&alreadyApplied)
		if err != nil {
			return err
		}
		if alreadyApplied > 0 {
			continue
		}

		sqlBytes, err := migrationFS.ReadFile("migrations/" + name)
		if err != nil {
			return err
		}
		if _, err := db.ExecContext(ctx, string(sqlBytes)); err != nil {
			return fmt.Errorf("migration %s failed: %w", name, err)
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO schema_migrations (name, applied_at) VALUES (?, ?)`,
			name, time.Now().UTC().Format(time.RFC3339)); err != nil {
			return fmt.Errorf("record migration %s failed: %w", name, err)
		}
	}
	return nil
}

func (s *Store) Close() error {
	if s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) SaveContract(ctx context.Context, repoKey string, contract types.ContextContract) error {
	payload, err := json.Marshal(contract)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO cached_contracts (repo_key, policy_revision, policy_tree_hash, contract_hash, contract_json, synced_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(repo_key) DO UPDATE SET
			policy_revision = excluded.policy_revision,
			policy_tree_hash = excluded.policy_tree_hash,
			contract_hash = excluded.contract_hash,
			contract_json = excluded.contract_json,
			synced_at = excluded.synced_at`,
		repoKey, contract.PolicyRevision, contract.PolicyTreeHash, contract.ContractHash, string(payload), time.Now().UTC().Format(time.RFC3339),
	)
	return err
}

func (s *Store) LoadContract(ctx context.Context, repoKey string) (types.ContextContract, bool, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT contract_json FROM cached_contracts WHERE repo_key = ?`, repoKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return types.ContextContract{}, false, nil
	}
	if err != nil {
		return types.ContextContract{}, false, err
	}
	var contract types.ContextContract
	if err := json.Unmarshal([]byte(raw), &contract); err != nil {
		return types.ContextContract{}, false, err
	}
	return contract, true, nil
}

func (s *Store) AddLesson(ctx context.Context, lesson LocalLesson) error {
	if lesson.CreatedAt == "" {
		lesson.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.ExecContext(ctx, `
		INSERT INTO local_lessons (lesson_id, applies_to, title, content, created_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(lesson_id) DO UPDATE SET
			applies_to = excluded.applies_to,
			title = excluded.title,
			content = excluded.content`,
		lesson.ID, lesson.AppliesTo, lesson.Title, lesson.Content, lesson.CreatedAt,
	)
	if err != nil {
		return err
	}

	_, _ = tx.ExecContext(ctx, `DELETE FROM local_lessons_fts WHERE lesson_id = ?`, lesson.ID)
	_, err = tx.ExecContext(ctx, `
		INSERT INTO local_lessons_fts (lesson_id, applies_to, title, content)
		VALUES (?, ?, ?, ?)`,
		lesson.ID, lesson.AppliesTo, lesson.Title, lesson.Content,
	)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) SearchLessons(ctx context.Context, query string, limit int) ([]LocalLesson, error) {
	if limit < 1 {
		limit = defaultLimit
	}
	ftsQuery := formatFTSQuery(query)
	if ftsQuery == "" {
		return []LocalLesson{}, nil
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT l.lesson_id, l.applies_to, l.title, l.content, l.created_at
		FROM local_lessons_fts f
		JOIN local_lessons l ON l.lesson_id = f.lesson_id
		WHERE local_lessons_fts MATCH ?
		LIMIT ?`, ftsQuery, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	results := []LocalLesson{}
	for rows.Next() {
		var item LocalLesson
		if err := rows.Scan(&item.ID, &item.AppliesTo, &item.Title, &item.Content, &item.CreatedAt); err != nil {
			return nil, err
		}
		results = append(results, item)
	}
	return results, rows.Err()
}


func formatFTSQuery(raw string) string {
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return ""
	}
	quoted := make([]string, 0, len(fields))
	for _, token := range fields {
		escaped := strings.ReplaceAll(token, `"`, `""`)
		quoted = append(quoted, `"`+escaped+`"`)
	}
	return strings.Join(quoted, " ")
}

func (s *Store) SaveWorktreeTask(ctx context.Context, branch, worktreePath, contractHash, allowedDirs string) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO worktree_tasks (branch_name, worktree_path, contract_hash, allowed_dirs, created_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(branch_name) DO UPDATE SET
			worktree_path = excluded.worktree_path,
			contract_hash = excluded.contract_hash,
			allowed_dirs = excluded.allowed_dirs`,
		branch, worktreePath, contractHash, allowedDirs, time.Now().UTC().Format(time.RFC3339),
	)
	return err
}

func (s *Store) DeleteWorktreeTask(ctx context.Context, branch string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM worktree_tasks WHERE branch_name = ?`, branch)
	return err
}

func (s *Store) DeleteWorktreeTaskByPath(ctx context.Context, worktreePath string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM worktree_tasks WHERE worktree_path = ?`, worktreePath)
	return err
}

func (s *Store) ListWorktreeTasks(ctx context.Context) ([]WorktreeTask, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT branch_name, worktree_path, contract_hash, allowed_dirs, created_at
		FROM worktree_tasks
		ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	tasks := []WorktreeTask{}
	for rows.Next() {
		var task WorktreeTask
		if err := rows.Scan(&task.BranchName, &task.WorktreePath, &task.ContractHash, &task.AllowedDirs, &task.CreatedAt); err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}
	return tasks, rows.Err()
}

func (s *Store) EnqueueSync(ctx context.Context, kind string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO offline_sync_queue (kind, payload_json, created_at)
		VALUES (?, ?, ?)`,
		kind, string(raw), time.Now().UTC().Format(time.RFC3339),
	)
	return err
}

func (s *Store) PendingSyncCount(ctx context.Context) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM offline_sync_queue`).Scan(&count)
	return count, err
}
