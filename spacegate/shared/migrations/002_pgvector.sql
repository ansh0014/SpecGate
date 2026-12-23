-- =============================================================================
-- SpecGate Hybrid Semantic Memory Schema (002_pgvector.sql)
-- Advisory-only pgvector embeddings for past bugs, ADRs, and engineering lessons.
-- Semantic matches never establish mandatory policy unless promoted by a human.
-- =============================================================================

CREATE EXTENSION IF NOT EXISTS vector;

CREATE TABLE IF NOT EXISTS lessons (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id     UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    repository_id UUID NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    source_type   TEXT NOT NULL CHECK (source_type IN ('ADR', 'INCIDENT', 'LESSON', 'VIOLATION')),
    source_ref    TEXT NOT NULL,
    title         TEXT NOT NULL,
    content       TEXT NOT NULL,
    applies_to    TEXT[] NOT NULL DEFAULT ARRAY[]::TEXT[],
    status        TEXT NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT', 'APPROVED', 'DEPRECATED')),
    approved_by   TEXT,
    approved_at   TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_lessons_tenant_repo_status
    ON lessons (tenant_id, repository_id, status);

CREATE TABLE IF NOT EXISTS memory_chunks (
    id                      UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    lesson_id               UUID REFERENCES lessons(id) ON DELETE CASCADE,
    tenant_id               UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    repository_id           UUID NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    source_type             TEXT NOT NULL CHECK (source_type IN ('ADR', 'INCIDENT', 'LESSON', 'VIOLATION')),
    source_ref              TEXT NOT NULL,
    status                  TEXT NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT', 'APPROVED', 'DEPRECATED')),
    chunk_index             INTEGER NOT NULL CHECK (chunk_index >= 0),
    content                 TEXT NOT NULL,
    content_sha256          TEXT NOT NULL CHECK (content_sha256 ~ '^[0-9a-f]{64}$'),
    embedding_model_version TEXT NOT NULL,
    metadata                JSONB NOT NULL DEFAULT '{}'::jsonb,
    embedding               vector(1536) NOT NULL,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT memory_metadata_object CHECK (jsonb_typeof(metadata) = 'object'),
    CONSTRAINT memory_chunk_dedup UNIQUE (tenant_id, repository_id, content_sha256, embedding_model_version)
);

CREATE INDEX IF NOT EXISTS idx_memory_chunks_lookup
    ON memory_chunks (tenant_id, repository_id, status, embedding_model_version);

CREATE INDEX IF NOT EXISTS idx_memory_chunks_hnsw
    ON memory_chunks USING hnsw (embedding vector_cosine_ops)
    WITH (m = 16, ef_construction = 64);

DROP TRIGGER IF EXISTS trg_lessons_updated_at ON lessons;
CREATE TRIGGER trg_lessons_updated_at BEFORE UPDATE ON lessons FOR EACH ROW EXECUTE FUNCTION set_updated_at();

DROP TRIGGER IF EXISTS trg_memory_chunks_updated_at ON memory_chunks;
CREATE TRIGGER trg_memory_chunks_updated_at BEFORE UPDATE ON memory_chunks FOR EACH ROW EXECUTE FUNCTION set_updated_at();
