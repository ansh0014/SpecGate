# Consistency Model, Concurrency & Cryptographic Provenance

## 1. Consistency Matrix by Subsystem

SpecGate **never** compromises deterministic governance for eventual consistency:

| Subsystem | Consistency Model | Rationale |
|---|---|---|
| Active Policies & Spec Graph Rules | **Strong (Authoritative PG Primary Read)** | Merge gates and contract compilation must reflect the latest approved rules. |
| Approved & Expired Policy Exceptions | **Strong + Read-Time Expiry Guard (`expires_at > NOW()`)** | An expired exception must stop waiving a rule immediately, even if the background sweeper is delayed. |
| Human Conflict Resolutions | **Strong (Serializable / OCC)** | Prevents two maintainers from silently overwriting each other's conflict resolution. |
| Release Verification & Policy Tamper Checks | **Strong (Authoritative `policy_revision` + `origin/main`)** | Kafka delivery lag must **never** allow a stale contract to pass a merge gate. |
| Tier 1 Local SQLite Cache | **Bounded Staleness (`OFFLINE_CACHED`)** | Supports `<20ms` offline local dev; CI/Cloud gates always re-verify against authoritative revisions. |
| Semantic Memory (`pgvector` HNSW) & Embeddings | **Eventual Consistency (seconds–minutes)** | Advisory hints do not gate merges; async indexing isolates external API latency. |
| Dashboard Projections & Analytics | **Eventual Consistency** | Safe to serve from read replicas or async projections. |

---

## 2. Optimistic Concurrency Control (OCC), Versioning & Stale Rejection

* **Aggregate Revision (`aggregate_revision BIGINT`):** Every mutable aggregate (`repository_policy`, `specification`, `contract`, `conflict`) carries a monotonically increasing integer revision updated atomically:
  ```sql
  UPDATE graph.spec_nodes
     SET payload = $1, revision = revision + 1, updated_at = NOW()
   WHERE id = $2 AND tenant_id = $3 AND revision = $4;
  ```
  If `0` rows are updated, the service returns `FAILED_PRECONDITION (409 Conflict)` rather than silently overwriting concurrent edits.
* **Stale Event Rejection:** Kafka consumers compare incoming `event.aggregate_revision` against the stored `last_applied_revision`. Out-of-order stale events (`incoming <= stored`) are safely acknowledged and discarded.
* **Idempotency Keys:** All mutating RPCs accept `idempotency_key` (UUID) enforced via unique DB constraints so client/network retries return the original result without duplicating state.
* **Compact Contract vs. Full Policy Bundle:**
  * **Agent-Facing Context Contract (`<1,500` tokens):** Compact JSON delivered via MCP to AI agents (active guardrails, ACs, advisory warnings, `contract_hash`, `policy_revision`).
  * **Executable Policy Bundle:** Complete machine-verifiable rule set + active exceptions + `policy_tree_hash` (Git tree SHA of `.specgate/` at `base_sha`), evaluated by `verifier`—so token truncation for the LLM **never** drops a mandatory enforcement rule!

---

## 3. Diagram #8 — Context Contract Compilation Sequence

```mermaid
sequenceDiagram
    participant Caller as CLI / MCP / Web UI
    participant GW as api-gateway
    participant Comp as spec-compiler (Python)
    participant Graph as spec-graph (Go)
    participant Mem as hybrid-memory (Python)
    participant PG as PostgreSQL Primary

    Caller->>GW: POST /api/v1/contracts/compile (repo, scope)
    GW->>Comp: gRPC CompileContract(tenant, repo, scope)
    par Authoritative Policy
        Comp->>Graph: gRPC ResolveEffectivePolicy(repo, scope) [300ms]
        Graph->>PG: Recursive CTE (SUPERSEDES / APPLIES_TO / Active Exceptions)
        PG-->>Graph: Authoritative Rules + policy_revision
        Graph-->>Comp: EffectivePolicyBundle
    and Advisory Memory (Soft Timeout)
        Comp->>Mem: gRPC SearchAdvisoryMemory(repo, scope) [150ms]
        Mem->>PG: pgvector HNSW Cosine Search (APPROVED lessons only)
        PG-->>Mem: Top-K Advisory Lessons
        Mem-->>Comp: AdvisoryLessons (or graceful degrade)
    end
    Comp->>Comp: Detect same-tier conflicts + apply 1,500-token budget + SHA-256 hash
    Comp->>PG: TX: Save Contract + Outbox(ContractCompiled)
    Comp-->>GW: ContextContract (READY or CONFLICT_PENDING)
    GW-->>Caller: 200 OK
```

---

## 4. Diagram #9 — Specification Update & Contract Invalidation Sequence

```mermaid
sequenceDiagram
    participant Sync as repo-sync / spec-graph
    participant PG as PostgreSQL Primary
    participant CDC as outbox-cdc -> Kafka
    participant Comp as spec-compiler
    participant Ver as verifier (Release Gate)

    Sync->>PG: TX: Bump policy_revision (v7 -> v8) + Outbox(PolicyUpdated v8)
    PG->>CDC: Stream PolicyUpdated (v8)
    CDC->>Comp: Consume PolicyUpdated (v8)
    Comp->>PG: UPDATE contracts SET status='STALE' WHERE policy_revision < 8
    Comp->>PG: TX: Insert Outbox(ContractInvalidated)

    Note over Ver,PG: Even if Kafka is delayed and ContractInvalidated hasn't arrived yet:
    Ver->>PG: Authoritative check: expected_policy_revision (7) vs current (8)
    PG-->>Ver: Mismatch (7 != 8) -> REJECT (STALE_CONTRACT)
```

---

## 5. Hashing vs. Cryptographic Signatures vs. Trusted Attestations

SpecGate strictly distinguishes three security properties often conflated in developer tools:
1. **Cryptographic Hashing (`SHA-256`):** Detects *accidental corruption or content mismatch* (`base_sha`, `head_sha`, `policy_tree_hash`, `contract_hash`, `diff_hash`). **A hash alone proves zero provenance**—anyone (including a rogue agent) can hash a fake diff.
2. **Cryptographic Signature (`Ed25519`):** Proves *who* generated the statement (`audit-attestation` signing key held exclusively inside `audit-attestation`, unreachable by agents or developers).
3. **Trusted Attestation (`in-toto`-style Statement):** Binds the signed statement to a **trusted verification context** (CI runner or `verifier` fetching `origin/main` policy and Git diff directly from GitHub, never trusting unverified client-supplied diff strings):
   ```json
   {
     "predicateType": "https://specgate.dev/attestation/v1",
     "subject": { "repository": "org/repo", "baseSha": "...", "headSha": "..." },
     "predicate": {
       "policyTreeHash": "sha256:...",
       "policyRevision": 8,
       "contractHash": "sha256:...",
       "diffHash": "sha256:...",
       "verifierVersion": "1.2.0",
       "evidenceHash": "sha256:...",
       "policyModified": false,
       "verdict": "PASS"
     },
     "signature": { "keyId": "sg-key-2026-q4", "alg": "Ed25519", "sig": "base64..." }
   }
   ```
