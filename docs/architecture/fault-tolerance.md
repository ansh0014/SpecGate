# Fault Tolerance & 20 Distributed Failure Scenarios

## 1. Fail-Closed vs. Degrade-Gracefully Policy

| Subsystem / Operation | Failure Policy | Rationale |
|---|---|---|
| Release / Merge Gate Verification (`verifier` / CI) | **Fail Closed** | Never allow unverified code to pass a protected branch check. |
| Policy Tamper Check (`origin/main` `.specgate/`) | **Fail Closed** | Unreadable trusted base policy must block merge. |
| Authoritative Policy Revision Check (`spec-graph`) | **Fail Closed** | Cannot verify against unknown/stale policy revision. |
| Advisory Semantic Memory (`hybrid-memory` / `pgvector`) | **Degrade Gracefully** | Compilation proceeds with `advisoryDegraded: true` and deterministic guardrails intact. |
| External Embedding Provider (`embedding-worker`) | **Buffer & Retry (Async)** | Kafka retains events; online compilation & verification are 100% unaffected. |
| Local Developer Offline (`specgate-cli` + SQLite) | **Local Fail-Closed on Cached Rules** | Enforces cached rules offline; stamps `OFFLINE_CACHED` so CI still runs authoritative check. |

---

## 2. Diagram #11 — Deterministic Verification, Tamper Protection & Attestation

```mermaid
flowchart LR
    PR["PR Event / CLI Verify\n(base_sha, head_sha)"]
    Base["Fetch Trusted Policy\nfrom origin/main (NOT PR branch)"]
    Diff["Fetch Exact Git Diff\n+ Optional .go AST Files"]
    Rev["Authoritative Check\n(PG policy_revision +\nActive Exceptions)"]
    Tamper{"Diff touches\n.specgate/**?"}
    Engine["Deterministic Verifier\n(Hunk Diff + Guardrails\n+ Go AST + Optional Sandbox)"]
    Sign["audit-attestation\n(Ed25519 Signed Attestation)"]
    Gate["GitHub Checks API /\nLocal Exit Code (0 / 1)"]

    PR --> Base
    PR --> Diff
    Base --> Rev
    Diff --> Tamper
    Tamper -->|"Yes"| Engine
    Tamper -->|"No"| Engine
    Rev -->|"Revision Match"| Engine
    Rev -->|"Stale Revision"| Gate
    Engine -->|"Verdict + Violations\n+ policyModified flag"| Sign
    Sign --> Gate
```

---

## 3. Complete Analysis of All 20 Distributed Failure Scenarios

| # | Scenario | Expected System Behavior | Data-Loss Risk | Recovery Mechanism | Retry Policy | Consistency & User Impact |
|---|---|---|---|---|---|---|
| 1 | **Kafka broker failure** | With `RF=3, min.insync.replicas=2`: losing 1 broker triggers leader election in seconds; losing 2 halts Kafka writes cleanly while PG outbox buffers events. | **Zero** (committed rows remain in PG `outbox_events`). | Automatic Raft leader election (1 broker) or replay from PG outbox after quorum restore. | Producer `acks=all`, infinite idempotent retries with backoff. | Sync gRPC unaffected; async checks/indexing delayed seconds–minutes. |
| 2 | **Kafka consumer crash mid-processing** | Uncommitted offset is redelivered to another replica in the consumer group after rebalance. | **Zero** (manual offset commit occurs strictly *after* PG Tx commit). | Consumer group rebalance; `processed_events` deduplicates any partial retry. | At-least-once redelivery. | Brief processing delay (`<30s`); zero duplicate side effects. |
| 3 | **Duplicate event delivery** | Consumer hits `ON CONFLICT DO NOTHING` on `processed_events(event_id)` or skips `incoming_rev <= stored_rev`. | **Zero.** | Automatic no-op + offset commit. | None needed. | Invisible to users. |
| 4 | **Out-of-order events** | Partitioning by `tenant:repo` prevents most reordering; cross-partition or GitHub webhook reordering is caught by `aggregate_revision` and exact `(base_sha, head_sha)` checks. | **Zero.** | Stale events dropped; Checks API never overwrites newer `head_sha` with older `head_sha`. | None needed. | Newer commit stays authoritative. |
| 5 | **PostgreSQL primary failure** | Synchronous standby promoted (`RTO < 30s`); PgBouncer reconnects write pool; Debezium slot recreated if needed + Go outbox catch-up runs. | **Near-zero** (`RPO ≈ 0` with sync standby). | Automated HA failover + outbox catch-up. | gRPC `UNAVAILABLE` bounded retry (2–3 attempts). | `<30s` write interruption; local CLI continues offline via SQLite. |
| 6 | **Debezium connector failure** | Kafka Connect restarts task automatically; if persistent, Go Outbox Poller can take over publishing `outbox_events`. | **Zero** (rows persist in `outbox_events`). | Task restart from Kafka Connect offset topic, or Go Poller fallback. | Exponential backoff; DLQ for SMT transform errors. | Async delay; sync governance gates still enforce authoritative PG revisions. |
| 7 | **Excessive WAL accumulation** | `max_slot_wal_keep_size = 10GB` caps WAL retention so primary PG **never runs out of disk**; slot invalidates safely instead of crashing PG. | **Zero** (events remain in `outbox_events` table). | Recreate replication slot + run one-shot Go Outbox Catch-Up Poller from last published timestamp. | Alert at `2 GB` lag before `10 GB` cap. | Primary DB stays 100% healthy; async catch-up completes cleanly. |
| 8 | **`spec-compiler` unavailable** | `api-gateway` returns `503 SERVICE_UNAVAILABLE`; Kafka retains `SpecificationUpdated` events until recovery. | **Zero.** | Replica restart / auto-heal; Kafka consumers catch up on invalidations. | 2 bounded gRPC retries on `UNAVAILABLE`. | New cloud compilations blocked; local CLI uses cached SQLite contract; `verifier` still runs. |
| 9 | **`verifier` unavailable** | Cloud merge gates **fail closed** (`503`); `VerificationRequested` stays durable in Kafka; local CLI verifies offline via embedded Go engine. | **Zero.** | Replica recovery + Kafka partition replay. | 2 bounded gRPC retries; Kafka redelivery. | Cloud PR checks delayed (never falsely green); local dev unaffected. |
| 10 | **`api-gateway` replica failure** | Edge proxy health check removes dead replica within seconds and routes to healthy replicas. | **Zero** (stateless). | Replica replacement; in-flight clients retry idempotent requests. | Client-side bounded retry with idempotency key. | Sub-second blip at most. |
| 11 | **GitHub webhook delivery failure** | GitHub retries failed deliveries; if silently dropped, `repo-sync`'s periodic reconciliation sweep detects HEAD SHA drift and backfills. | **Zero.** | Scheduled HEAD SHA reconciliation against `repos.sync_cursors`. | GitHub backoff + periodic 5–15m sweep. | PR check appears slightly later after reconciliation. |
| 12 | **Embedding provider outage** | `embedding-worker` pauses partition consumption with exponential backoff; `hybrid-memory` serves existing HNSW vectors; `spec-compiler` degrades advisory search cleanly. | **Zero** (events buffered in Kafka). | Automatic resume when provider recovers. | Retry topic + exponential backoff; DLQ after 24h. | New lessons stay unindexed temporarily; **deterministic verification 100% unaffected**. |
| 13 | **Network partition between services** | gRPC deadlines expire fast (`150ms–5s`); advisory calls degrade; authoritative verification fails closed; Kafka pauses until partition heals. | **Zero** (outbox + Raft). | Automatic reconnection + `MaxConnectionAge` re-resolution. | Bounded gRPC retries; Kafka idempotent retries. | Deterministic safety preserved (no split-brain false `PASS`). |
| 14 | **Local developer working offline** | `specgate-cli` reads `.specgate/local.db` (SQLite WAL/FTS5), checks local `expires_at`, verifies diffs in `<20ms`, queues scorecards in `offline_sync_queue`. | **Zero** (durable SQLite WAL). | Auto-syncs queued items & pulls latest `policy_revision` on next online command. | Local queue retry on reconnect. | Local dev unblocked; scorecards marked `OFFLINE_CACHED` until CI verifies authoritatively. |
| 15 | **Policy update during verification** | `spec-graph` increments `policy_revision` atomically; `verifier` checks `expected_policy_revision` before persisting `PASS` (and GitHub check binds to `policy_tree_hash`). | **Zero.** | Returns `STALE_CONTRACT`; `repo-sync` triggers fresh `VerificationRequested` on new revision. | Automatic re-run on `PolicyUpdated`. | Stale `PASS` is **never** accepted at merge gate. |
| 16 | **Concurrent specification modifications** | PostgreSQL OCC (`WHERE revision = $expected`) accepts first writer and rejects second with `409 FAILED_PRECONDITION`. | **Zero** (no silent lost updates). | Caller re-fetches latest revision and merges/resolves conflict explicitly. | Client conflict resolution flow. | Prevents silent overwrites of engineering rules. |
| 17 | **Stale Context Contract** | `verifier` rejects verification whenever `contract.policy_revision < current_policy_revision` or `contract.status != 'READY'`. | **Zero.** | CLI/MCP triggers fresh `CompileContract`. | Automatic recompile in MCP `get_context_contract`. | Agent receives fresh rules before proceeding. |
| 18 | **Partial repository synchronization** | `repo-sync` writes `sync_cursors` + extracted specs + outbox **in one atomic PG transaction** per commit SHA. Partial fetches abort before commit. | **Zero.** | Kafka redelivers sync event and resumes cleanly from last committed cursor. | 3 retries + DLQ. | Compiler never sees half-synced repo specs. |
| 19 | **Poison event blocking a consumer** | Deserialization failure or exhausted retry count routes message to `specgate.<domain>.dlq.v1` and commits main partition offset. | **Zero** (retained 90 days in DLQ for inspection/replay). | Engineer fixes schema/bug and replays DLQ message. | 3 fast in-memory + 5 delayed retry-topic attempts → DLQ. | Partition stays unblocked for all other repositories. |
| 20 | **Deployment during active processing** | gRPC servers report `NOT_SERVING` on `SIGTERM`, send `GOAWAY` (`MaxConnectionAgeGrace: 30s`), finish in-flight RPCs; Kafka consumers finish batch, commit offsets, and `Close()`. | **Zero.** | Clean rolling drain + immediate Kafka rebalance. | Clients retry on `UNAVAILABLE` during handoff. | Zero-downtime rolling upgrades. |
