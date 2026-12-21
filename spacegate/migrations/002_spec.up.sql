CREATE TABLE IF NOT EXISTS contracts (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id     TEXT NOT NULL,
    issue_key     TEXT NOT NULL,
    contract_hash TEXT NOT NULL,
    source_fingerprint TEXT NOT NULL,
    status        TEXT NOT NULL CHECK (status IN ('READY', 'STALE', 'CONFLICT_PENDING')),
    payload       JSONB NOT NULL,
    compiled_at   TIMESTAMPTZ NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT contracts_payload_object CHECK (jsonb_typeof(payload) = 'object'),
    CONSTRAINT contracts_payload_fields CHECK (
        payload ?& ARRAY['issueKey', 'contractHash', 'status', 'guardrails', 'acceptanceCriteria', 'compiledAt']
        AND jsonb_typeof(payload -> 'guardrails') = 'array'
        AND jsonb_typeof(payload -> 'acceptanceCriteria') = 'array'
        AND payload ->> 'issueKey' = issue_key
        AND payload ->> 'contractHash' = contract_hash
        AND payload ->> 'status' = status
    ),
    CONSTRAINT contracts_hash_sha256 CHECK (contract_hash ~ '^[0-9a-f]{64}$'),
    CONSTRAINT contracts_fingerprint_sha256 CHECK (source_fingerprint ~ '^[0-9a-f]{64}$')
);

CREATE INDEX IF NOT EXISTS idx_contracts_issue
    ON contracts (tenant_id, issue_key, created_at DESC, id DESC);

CREATE TABLE IF NOT EXISTS scorecards (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id     TEXT NOT NULL,
    issue_key     TEXT NOT NULL,
    contract_hash TEXT NOT NULL,
    commit_sha    TEXT NOT NULL,
    diff_hash     TEXT NOT NULL,
    pr_url        TEXT,
    verdict       TEXT NOT NULL CHECK (verdict IN ('PASS', 'FAIL', 'INVALIDATED')),
    engine        TEXT NOT NULL CHECK (engine IN ('go-verifier', 'forge-fallback')),
    rules_evaluated  INTEGER NOT NULL DEFAULT 0 CHECK (rules_evaluated >= 0),
    critical_failures INTEGER NOT NULL DEFAULT 0 CHECK (critical_failures >= 0),
    warnings      INTEGER NOT NULL DEFAULT 0 CHECK (warnings >= 0),
    payload       JSONB NOT NULL,
    verified_at   TIMESTAMPTZ NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT scorecards_payload_object CHECK (jsonb_typeof(payload) = 'object'),
    CONSTRAINT scorecards_payload_fields CHECK (
        payload ?& ARRAY['issueKey', 'verdict', 'contractHash', 'commitSha', 'diffHash', 'engine', 'verifiedAt']
        AND payload ->> 'issueKey' = issue_key
        AND payload ->> 'verdict' = verdict
        AND payload ->> 'contractHash' = contract_hash
        AND payload ->> 'commitSha' = commit_sha
        AND payload ->> 'diffHash' = diff_hash
        AND payload ->> 'engine' = engine
    ),
    CONSTRAINT scorecards_contract_hash_sha256 CHECK (contract_hash ~ '^[0-9a-f]{64}$'),
    CONSTRAINT scorecards_diff_hash_sha256 CHECK (diff_hash ~ '^[0-9a-f]{64}$'),
    CONSTRAINT scorecards_pass_has_no_critical_failures CHECK (
        verdict <> 'PASS' OR critical_failures = 0
    )
);

CREATE INDEX IF NOT EXISTS idx_scorecards_issue
    ON scorecards (tenant_id, issue_key, created_at DESC, id DESC);

CREATE INDEX IF NOT EXISTS idx_scorecards_commit
    ON scorecards (tenant_id, issue_key, commit_sha, created_at DESC);

CREATE TABLE IF NOT EXISTS conflicts (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   TEXT NOT NULL,
    issue_key   TEXT NOT NULL,
    status      TEXT NOT NULL DEFAULT 'OPEN' CHECK (status IN ('OPEN', 'RESOLVED')),
    payload     JSONB NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    resolved_at TIMESTAMPTZ,
    CONSTRAINT conflicts_payload_object CHECK (jsonb_typeof(payload) = 'object'),
    CONSTRAINT conflicts_resolution_time CHECK (
        (status = 'OPEN' AND resolved_at IS NULL)
        OR (status = 'RESOLVED' AND resolved_at IS NOT NULL)
    )
);

CREATE INDEX IF NOT EXISTS idx_conflicts_issue
    ON conflicts (tenant_id, issue_key, status, created_at DESC, id DESC);
