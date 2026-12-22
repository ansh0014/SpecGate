CREATE TABLE IF NOT EXISTS contracts (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id          TEXT NOT NULL,
    repository_id      TEXT NOT NULL,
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

CREATE TABLE IF NOT EXISTS scorecards (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id         TEXT NOT NULL,
    repository_id     TEXT NOT NULL,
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

CREATE TABLE IF NOT EXISTS conflicts (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id     TEXT NOT NULL,
    repository_id TEXT NOT NULL,
    status        TEXT NOT NULL CHECK (status IN ('OPEN', 'RESOLVED')),
    details       TEXT NOT NULL,
    payload       JSONB NOT NULL,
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
