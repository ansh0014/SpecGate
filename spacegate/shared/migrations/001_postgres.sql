-- =============================================================================
-- SpecGate Core PostgreSQL Schema (001_postgres.sql)
-- Authoritative transactional tables: identity, webhooks, repos, spec graph,
-- contracts, conflicts, scorecards, audit attestations, outbox & idempotency.
-- =============================================================================

CREATE EXTENSION IF NOT EXISTS pgcrypto;

-- Shared BEFORE UPDATE trigger to keep updated_at current automatically.
CREATE OR REPLACE FUNCTION set_updated_at()
RETURNS TRIGGER AS $$
BEGIN
    NEW.updated_at = NOW();
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

-- -----------------------------------------------------------------------------
-- 1. Identity & Tenant Management
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS orgs (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    slug       TEXT NOT NULL UNIQUE,
    name       TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS tenants (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id     UUID NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
    slug       TEXT NOT NULL UNIQUE,
    status     TEXT NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE', 'SUSPENDED')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS api_keys (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id    UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    key_prefix   TEXT NOT NULL,
    key_hash     TEXT NOT NULL UNIQUE,
    scopes       TEXT[] NOT NULL DEFAULT ARRAY['read', 'verify'],
    expires_at   TIMESTAMPTZ,
    revoked_at   TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_api_keys_tenant ON api_keys (tenant_id, key_prefix);

CREATE TABLE IF NOT EXISTS tenant_quotas (
    tenant_id              UUID PRIMARY KEY REFERENCES tenants(id) ON DELETE CASCADE,
    max_requests_per_min   INTEGER NOT NULL DEFAULT 120 CHECK (max_requests_per_min > 0),
    max_repos              INTEGER NOT NULL DEFAULT 100 CHECK (max_repos > 0),
    max_embedding_jobs_day INTEGER NOT NULL DEFAULT 1000 CHECK (max_embedding_jobs_day > 0),
    updated_at             TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- -----------------------------------------------------------------------------
-- 2. GitHub Webhooks & Repository Sync
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS webhook_deliveries (
    delivery_id TEXT PRIMARY KEY,
    event_name  TEXT NOT NULL,
    tenant_id   UUID,
    received_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_webhook_deliveries_received ON webhook_deliveries (received_at DESC);

CREATE TABLE IF NOT EXISTS repositories (
    id                     UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id              UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    external_repo_id       TEXT NOT NULL,
    full_name              TEXT NOT NULL,
    default_branch         TEXT NOT NULL DEFAULT 'main',
    github_installation_id BIGINT,
    policy_revision        BIGINT NOT NULL DEFAULT 1 CHECK (policy_revision >= 1),
    policy_tree_hash       TEXT,
    status                 TEXT NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE', 'SUSPENDED')),
    created_at             TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at             TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_repo_tenant_external UNIQUE (tenant_id, external_repo_id)
);

CREATE INDEX IF NOT EXISTS idx_repositories_tenant ON repositories (tenant_id, full_name);

CREATE TABLE IF NOT EXISTS sync_cursors (
    repository_id UUID PRIMARY KEY REFERENCES repositories(id) ON DELETE CASCADE,
    last_head_sha TEXT NOT NULL,
    etag          TEXT,
    synced_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- -----------------------------------------------------------------------------
-- 3. Deterministic Spec Graph & Time-Bounded Policy Exceptions
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS spec_nodes (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id     UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    repository_id UUID NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    node_type     TEXT NOT NULL CHECK (node_type IN ('ADR', 'RULE', 'MODULE', 'LESSON', 'EXCEPTION')),
    ref           TEXT NOT NULL,
    status        TEXT NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE', 'SUPERSEDED', 'EXPIRED')),
    revision      BIGINT NOT NULL DEFAULT 1 CHECK (revision >= 1),
    payload       JSONB NOT NULL DEFAULT '{}'::jsonb,
    expires_at    TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT spec_nodes_payload_object CHECK (jsonb_typeof(payload) = 'object')
);

CREATE INDEX IF NOT EXISTS idx_spec_nodes_repo_active
    ON spec_nodes (tenant_id, repository_id, node_type)
    WHERE status = 'ACTIVE';

CREATE TABLE IF NOT EXISTS spec_edges (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id    UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    from_node_id UUID NOT NULL REFERENCES spec_nodes(id) ON DELETE CASCADE,
    to_node_id   UUID NOT NULL REFERENCES spec_nodes(id) ON DELETE CASCADE,
    edge_type    TEXT NOT NULL CHECK (edge_type IN ('SUPERSEDES', 'APPLIES_TO', 'BLOCKS', 'DEPENDS_ON')),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT spec_edges_no_self_loop CHECK (from_node_id <> to_node_id),
    CONSTRAINT uq_spec_edge UNIQUE (tenant_id, from_node_id, to_node_id, edge_type)
);

CREATE INDEX IF NOT EXISTS idx_spec_edges_to ON spec_edges (tenant_id, to_node_id, edge_type);

CREATE TABLE IF NOT EXISTS policy_exceptions (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id     UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    repository_id UUID NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    rule_id       TEXT NOT NULL,
    path_glob     TEXT NOT NULL,
    reason        TEXT NOT NULL,
    approved_by   TEXT NOT NULL,
    expires_at    TIMESTAMPTZ NOT NULL,
    revoked_at    TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_policy_exceptions_active
    ON policy_exceptions (tenant_id, repository_id, rule_id, expires_at)
    WHERE revoked_at IS NULL;

-- -----------------------------------------------------------------------------
-- 4. Context Contracts & Conflicts
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS contracts (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id          UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    repository_id      UUID NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    policy_revision    BIGINT NOT NULL CHECK (policy_revision >= 1),
    policy_tree_hash   TEXT NOT NULL CHECK (policy_tree_hash ~ '^[0-9a-f]{40,64}$'),
    contract_hash      TEXT NOT NULL CHECK (contract_hash ~ '^[0-9a-f]{64}$'),
    source_fingerprint TEXT NOT NULL CHECK (source_fingerprint ~ '^[0-9a-f]{64}$'),
    status             TEXT NOT NULL CHECK (status IN ('READY', 'STALE', 'CONFLICT_PENDING')),
    payload            JSONB NOT NULL,
    compiled_at        TIMESTAMPTZ NOT NULL,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT contracts_payload_object CHECK (jsonb_typeof(payload) = 'object')
);

CREATE INDEX IF NOT EXISTS idx_contracts_repo_rev
    ON contracts (tenant_id, repository_id, policy_revision DESC, created_at DESC);

CREATE TABLE IF NOT EXISTS conflicts (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id     UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    repository_id UUID NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    status        TEXT NOT NULL CHECK (status IN ('OPEN', 'RESOLVED')),
    details       TEXT NOT NULL,
    resolution    TEXT,
    resolved_by   TEXT,
    payload       JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    resolved_at   TIMESTAMPTZ,
    CONSTRAINT conflicts_payload_object CHECK (jsonb_typeof(payload) = 'object'),
    CONSTRAINT conflicts_resolved_at_matches_status CHECK (
        (status = 'OPEN' AND resolved_at IS NULL)
        OR (status = 'RESOLVED' AND resolved_at IS NOT NULL)
    )
);

CREATE INDEX IF NOT EXISTS idx_conflicts_repo_status
    ON conflicts (tenant_id, repository_id, status, created_at DESC);

-- -----------------------------------------------------------------------------
-- 5. Deterministic Verification Scorecards & Signed Attestations
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS scorecards (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id         UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    repository_id     UUID NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    policy_revision   BIGINT NOT NULL CHECK (policy_revision >= 1),
    policy_tree_hash  TEXT NOT NULL CHECK (policy_tree_hash ~ '^[0-9a-f]{40,64}$'),
    policy_modified   BOOLEAN NOT NULL DEFAULT FALSE,
    contract_hash     TEXT NOT NULL CHECK (contract_hash ~ '^[0-9a-f]{64}$'),
    base_sha          TEXT NOT NULL,
    head_sha          TEXT NOT NULL,
    pr_url            TEXT,
    diff_hash         TEXT NOT NULL CHECK (diff_hash ~ '^[0-9a-f]{64}$'),
    verdict           TEXT NOT NULL CHECK (verdict IN ('PASS', 'FAIL', 'INVALIDATED')),
    mode              TEXT NOT NULL CHECK (mode IN ('AUTHORITATIVE', 'OFFLINE_CACHED')),
    engine            TEXT NOT NULL CHECK (engine IN ('go-verifier', 'cli-local')),
    verifier_version  TEXT NOT NULL,
    rules_evaluated   INTEGER NOT NULL DEFAULT 0 CHECK (rules_evaluated >= 0),
    critical_failures INTEGER NOT NULL DEFAULT 0 CHECK (critical_failures >= 0),
    warnings          INTEGER NOT NULL DEFAULT 0 CHECK (warnings >= 0),
    payload           JSONB NOT NULL,
    verified_at       TIMESTAMPTZ NOT NULL,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT scorecards_payload_object CHECK (jsonb_typeof(payload) = 'object'),
    CONSTRAINT scorecards_pass_has_no_critical_failures CHECK (
        verdict <> 'PASS' OR critical_failures = 0
    )
);

CREATE INDEX IF NOT EXISTS idx_scorecards_repo_head
    ON scorecards (tenant_id, repository_id, head_sha, verified_at DESC);

CREATE TABLE IF NOT EXISTS attestations (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id        UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    repository_id    UUID NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    scorecard_id     UUID NOT NULL REFERENCES scorecards(id) ON DELETE CASCADE,
    base_sha         TEXT NOT NULL,
    head_sha         TEXT NOT NULL,
    policy_tree_hash TEXT NOT NULL,
    contract_hash    TEXT NOT NULL,
    diff_hash        TEXT NOT NULL,
    verdict          TEXT NOT NULL CHECK (verdict IN ('PASS', 'FAIL', 'INVALIDATED')),
    signing_key_id   TEXT NOT NULL,
    signature_b64    TEXT NOT NULL,
    statement        JSONB NOT NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT attestations_statement_object CHECK (jsonb_typeof(statement) = 'object')
);

CREATE INDEX IF NOT EXISTS idx_attestations_repo_head
    ON attestations (tenant_id, repository_id, head_sha, created_at DESC);

CREATE TABLE IF NOT EXISTS audit_log (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id     UUID NOT NULL,
    repository_id UUID,
    actor         TEXT NOT NULL,
    action        TEXT NOT NULL,
    resource_type TEXT NOT NULL,
    resource_id   TEXT NOT NULL,
    details       JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_audit_log_tenant_time ON audit_log (tenant_id, created_at DESC);

-- -----------------------------------------------------------------------------
-- 6. Transactional Outbox & Consumer Idempotency
-- -----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS outbox_events (
    event_id           UUID PRIMARY KEY,
    event_type         TEXT NOT NULL,
    schema_version     SMALLINT NOT NULL DEFAULT 1,
    topic              TEXT NOT NULL,
    partition_key      TEXT NOT NULL,
    tenant_id          UUID NOT NULL,
    repository_id      UUID,
    aggregate_type     TEXT NOT NULL,
    aggregate_id       UUID NOT NULL,
    aggregate_revision BIGINT NOT NULL,
    correlation_id     UUID NOT NULL,
    causation_id       UUID,
    traceparent        TEXT NOT NULL DEFAULT '',
    payload            BYTEA NOT NULL,
    published_at       TIMESTAMPTZ,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_outbox_unpublished
    ON outbox_events (created_at)
    WHERE published_at IS NULL;

CREATE TABLE IF NOT EXISTS processed_events (
    consumer_group TEXT NOT NULL,
    event_id       UUID NOT NULL,
    processed_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (consumer_group, event_id)
);

-- -----------------------------------------------------------------------------
-- 7. Automatic updated_at Triggers
-- -----------------------------------------------------------------------------
DROP TRIGGER IF EXISTS trg_orgs_updated_at ON orgs;
CREATE TRIGGER trg_orgs_updated_at BEFORE UPDATE ON orgs FOR EACH ROW EXECUTE FUNCTION set_updated_at();

DROP TRIGGER IF EXISTS trg_tenants_updated_at ON tenants;
CREATE TRIGGER trg_tenants_updated_at BEFORE UPDATE ON tenants FOR EACH ROW EXECUTE FUNCTION set_updated_at();

DROP TRIGGER IF EXISTS trg_repositories_updated_at ON repositories;
CREATE TRIGGER trg_repositories_updated_at BEFORE UPDATE ON repositories FOR EACH ROW EXECUTE FUNCTION set_updated_at();

DROP TRIGGER IF EXISTS trg_spec_nodes_updated_at ON spec_nodes;
CREATE TRIGGER trg_spec_nodes_updated_at BEFORE UPDATE ON spec_nodes FOR EACH ROW EXECUTE FUNCTION set_updated_at();

DROP TRIGGER IF EXISTS trg_contracts_updated_at ON contracts;
CREATE TRIGGER trg_contracts_updated_at BEFORE UPDATE ON contracts FOR EACH ROW EXECUTE FUNCTION set_updated_at();
