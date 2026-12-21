CREATE TABLE IF NOT EXISTS memory_chunks (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   TEXT NOT NULL,
    source_type TEXT NOT NULL CHECK (source_type IN ('ADR', 'INCIDENT', 'JIRA_COMMENT', 'VIOLATION')),
    source_ref  TEXT NOT NULL,
    chunk_index INTEGER NOT NULL CHECK (chunk_index >= 0),
    content     TEXT NOT NULL,
    metadata    JSONB NOT NULL DEFAULT '{}'::jsonb,
    embedding   vector(1536) NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT memory_metadata_object CHECK (jsonb_typeof(metadata) = 'object'),
    CONSTRAINT memory_chunk_identity UNIQUE (tenant_id, source_type, source_ref, chunk_index)
);

CREATE INDEX IF NOT EXISTS idx_memory_tenant
    ON memory_chunks (tenant_id, source_type);

CREATE INDEX IF NOT EXISTS idx_memory_hnsw
    ON memory_chunks USING hnsw (embedding vector_cosine_ops);
