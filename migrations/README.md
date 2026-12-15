# `migrations/` — PostgreSQL & `pgvector` Schema Migrations

## What This Folder Does
Holds ordered, reversible SQL migrations for SpecGate's PostgreSQL 16 + `pgvector` database (run via `golang-migrate` or `deploy/scripts/migrate.sh`):
- `001_vec.{up,down}.sql` — Enables `pgvector` (`vector`) and `pgcrypto` extensions.
- `002_spec.{up,down}.sql` — Creates `contracts`, `scorecards`, and `conflicts` audit tables.
- `003_mem.{up,down}.sql` — Creates `memory_chunks` with a `vector(1536)` embedding column and an **HNSW** cosine-similarity index for long-term architectural memory.

---

## Boilerplate

### `001_vec.up.sql` / `001_vec.down.sql`
```sql
-- 001_vec.up.sql
CREATE EXTENSION IF NOT EXISTS vector;
CREATE EXTENSION IF NOT EXISTS pgcrypto;

-- 001_vec.down.sql
DROP EXTENSION IF EXISTS vector;
```

### `002_spec.up.sql` / `002_spec.down.sql`
```sql
-- 002_spec.up.sql
CREATE TABLE IF NOT EXISTS contracts (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id     TEXT NOT NULL,
    issue_key     TEXT NOT NULL,
    contract_hash TEXT NOT NULL,
    status        TEXT NOT NULL CHECK (status IN ('READY', 'STALE', 'CONFLICT_PENDING')),
    payload       JSONB NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_contracts_issue ON contracts (tenant_id, issue_key, created_at DESC);

CREATE TABLE IF NOT EXISTS scorecards (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id         TEXT NOT NULL,
    issue_key         TEXT NOT NULL,
    contract_hash     TEXT NOT NULL,
    commit_sha        TEXT NOT NULL,
    diff_hash         TEXT NOT NULL,
    verdict           TEXT NOT NULL CHECK (verdict IN ('PASS', 'FAIL', 'INVALIDATED')),
    engine            TEXT NOT NULL,
    payload           JSONB NOT NULL,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_scorecards_issue ON scorecards (tenant_id, issue_key, created_at DESC);

-- 002_spec.down.sql
DROP TABLE IF EXISTS scorecards;
DROP TABLE IF EXISTS contracts;
```

### `003_mem.up.sql` / `003_mem.down.sql`
```sql
-- 003_mem.up.sql
CREATE TABLE IF NOT EXISTS memory_chunks (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   TEXT NOT NULL,
    source_type TEXT NOT NULL CHECK (source_type IN ('ADR', 'INCIDENT', 'JIRA_COMMENT', 'VIOLATION')),
    source_ref  TEXT NOT NULL,
    content     TEXT NOT NULL,
    metadata    JSONB NOT NULL DEFAULT '{}'::jsonb,
    embedding   vector(1536) NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_memory_tenant ON memory_chunks (tenant_id, source_type);
CREATE INDEX IF NOT EXISTS idx_memory_hnsw ON memory_chunks USING hnsw (embedding vector_cosine_ops);

-- 003_mem.down.sql
DROP TABLE IF EXISTS memory_chunks;
```
