

CREATE TABLE IF NOT EXISTS cached_contracts (
    repo_key         TEXT PRIMARY KEY,
    policy_revision  INTEGER NOT NULL,
    policy_tree_hash TEXT NOT NULL,
    contract_hash    TEXT NOT NULL,
    contract_json    TEXT NOT NULL,
    synced_at        TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS cached_exceptions (
    exception_id TEXT PRIMARY KEY,
    rule_id      TEXT NOT NULL,
    path_glob    TEXT NOT NULL,
    reason       TEXT NOT NULL,
    approved_by  TEXT NOT NULL,
    expires_at   TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS local_lessons (
    lesson_id  TEXT PRIMARY KEY,
    applies_to TEXT NOT NULL,
    title      TEXT NOT NULL,
    content    TEXT NOT NULL,
    created_at TEXT NOT NULL
);

CREATE VIRTUAL TABLE IF NOT EXISTS local_lessons_fts USING fts5(
    lesson_id UNINDEXED,
    applies_to,
    title,
    content
);

CREATE TABLE IF NOT EXISTS worktree_tasks (
    branch_name   TEXT PRIMARY KEY,
    worktree_path TEXT NOT NULL,
    contract_hash TEXT NOT NULL,
    allowed_dirs  TEXT NOT NULL,
    created_at    TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS offline_sync_queue (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    kind         TEXT NOT NULL,
    payload_json TEXT NOT NULL,
    created_at   TEXT NOT NULL
);
