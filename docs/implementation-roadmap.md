# SpecGate Phased Implementation, Testing & Chaos Roadmap

> **Scope:** Deployment-agnostic engineering roadmap covering Protobuf contracts, Tier 1 Local Engine, Tier 2 Distributed Services, Event-Driven Outbox/Kafka/CDC, Hybrid Memory, Testing, Load Testing, and Distributed Failure Testing.

---

## 1. Phased Implementation Roadmap

### Phase 1 — Canonical Contracts, Schemas & Database Foundation
* Define all Protobuf v3 contracts under `proto/specgate/{common,identity,compiler,graph,memory,verifier,audit,events}/v1/` with `buf` lint and breaking-change checks.
* Finalize PostgreSQL 16 + `pgvector` schema-per-service migrations (`identity`, `webhooks`, `repos`, `graph`, `compiler`, `verification`, `memory`, `audit`, daily-partitioned `outbox_events`) with Row-Level Security (RLS) policies and `outbox_events` insert-only publication.
* Implement shared Go & Python OTel instrumentation helpers (`traceparent` injection/extraction for HTTP, gRPC, PG outbox, and Kafka headers).

### Phase 2 — Tier 1 Local Execution Plane (`specgate-cli` + Embedded SQLite)
* Implement embedded SQLite store (`.specgate/local.db`, WAL mode + FTS5) for cached contracts, active exceptions, local lessons, worktree bindings, and `offline_sync_queue`.
* Complete deterministic diff/AST engine with `--trusted-base origin/main` policy loading, `.specgate/**` tamper detection, and time-bounded exception expiry (`expires_at > NOW()`).
* Ship `specgate` CLI subcommands (`init`, `compile`, `verify`, `mcp` over `stdio`, `worktree`, `remember`) and a GitHub Action workflow template.

### Phase 3 — Tier 2 Synchronous gRPC Core
* Implement `identity-tenant` (Ed25519 JWT issuance, JWKS, hashed API keys, tenant quotas) and `api-gateway` (HTTP/3 + HTTP/2 edge proxy integration, local JWKS verification, tenant-aware rate limiting, gRPC client-side `round_robin` + `MaxConnectionAge`).
* Implement `spec-graph` (Go recursive CTE traversal + cycle rejection + OCC `revision` checks) and `spec-compiler` (Python 4-tier resolver, conflict detector, 1,500-token budgeter).
* Implement `verifier` (`VerifyDiff` unary + `VerifyStream` client-streaming gRPC) and `audit-attestation` (isolated Ed25519 attestation signing).

### Phase 4 — Transactional Outbox, Kafka (KRaft) & GitHub App Integration
* Implement transactional outbox writes across all event-producing services + Go Outbox Poller baseline + Debezium `EventRouter` SMT connector configuration with `max_slot_wal_keep_size` guardrails.
* Implement `webhook-ingress` (GitHub HMAC verification, `delivery_id` dedup, `<40ms` `202 Accepted`) and `repo-sync` (GitHub App installation tokens, incremental diff/tree fetching, exact `head_sha` Checks API updates, periodic reconciliation sweep).
* Wire Kafka retry topics, DLQ routing, `processed_events` idempotency, and graceful shutdown drain.

### Phase 5 — Hybrid Memory, Embedding Workers & Web Dashboard (`frontend/`)
* Implement `hybrid-memory` (human approval gate `DRAFT → APPROVED`, RLS-enforced `pgvector` HNSW search, lesson-to-rule promotion) and `embedding-worker` (Kafka consumer with `content_sha256` dedup, model version tagging, `429` pause/resume backoff).
* Build React + TypeScript `frontend/` (Contracts & Conflicts, Time-Bounded Exceptions, Live Diff Playground, Spec Graph & Advisory Memory Explorer, Attestation Audit Log).
* Wire OpenTelemetry → Grafana Tempo → Grafana dashboards and TraceQL alerts.

### Phase 6 — Isolated Execution Plane & Hardening
* Implement the separate ephemeral **Isolated Execution Plane** (zero egress, zero secrets, strict cgroup limits) for optional remote repository test execution.
* Execute full load-testing and distributed failure-testing suites below before general availability.

---

## 2. Testing Strategy

| Layer | Scope & Tooling | Mandatory Assertions |
|---|---|---|
| **Unit Tests** | Go (`go test -race ./...`), Python (`pytest`), TypeScript (`vitest`) | Hunk diff parser edge cases (deleted/renamed/quoted files), multi-line imports, `**` globs, Go AST, OCC revision conflicts, cycle rejection in Spec Graph, SQLite WAL/FTS5 offline expiry. |
| **Contract Tests** | `buf breaking`, Protobuf round-trip tests, JSON Schema parity tests | Zero wire drift between Go, Python, CLI, and `frontend/`. |
| **Integration Tests** | Real PostgreSQL 16 + `pgvector`, Kafka (KRaft), Debezium, PgBouncer | End-to-end atomic outbox → Debezium → Kafka → consumer `processed_events` idempotency; PostgreSQL RLS cross-tenant isolation (`tenant A` can never read `tenant B` vectors or contracts); gRPC mTLS SAN allowlist enforcement. |
| **Security & Tamper Tests** | Automated adversarial PR fixtures | PR modifying `.specgate/**` sets `policyModified=true`; forged `X-Tenant-Id` header rejected; expired exception rejected at read time; replayed GitHub `X-GitHub-Delivery` returns `200` no-op. |

---

## 3. Load-Testing Strategy

Validate throughput, latency, and connection-balancing invariants across synthetic multi-tenant workloads (`k6` / `ghz` for HTTP/3 & gRPC; Kafka producer load generators):
1. **gRPC Load-Distribution Test:** Scale `verifier` from `2 → 6` replicas under sustained load and assert traffic distributes evenly across all 6 replicas (verifying `round_robin` + `MaxConnectionAge`, catching sticky L4 regressions).
2. **Webhook Burst Test:** Inject `10×` burst of GitHub `pull_request` webhooks and verify `webhook-ingress` maintains p95 `<50ms` while Kafka buffers downstream `repo-sync` and `verifier` cleanly without dropping events.
3. **Noisy-Neighbor Isolation Test:** Flood 1 tenant with 500 concurrent embedding/compile jobs and verify a second tenant's p95 verification latency stays within SLA.
4. **`pgvector` HNSW Scale Test:** Populate `1M` and `5M` `1536`-dim chunks across 1,000 tenants and measure tenant-filtered HNSW p95 latency and RAM footprint (evaluating `halfvec` threshold).

---

## 4. Distributed Failure & Chaos-Testing Strategy

Automate fault-injection tests covering all 20 scenarios in [fault-tolerance.md](file:///d:/Project-l/SpecGate/docs/architecture/fault-tolerance.md):
1. **Broker & Consumer Chaos:** Kill 1 Kafka broker during active PR bursts (`0` lost events); kill `verifier` / `embedding-worker` mid-batch and verify exact-once side-effect idempotency via `processed_events`.
2. **Debezium & WAL Chaos:** Halt Debezium connector, generate outbox load, verify `max_slot_wal_keep_size` protects PostgreSQL primary disk, then verify Go Outbox Catch-Up Poller recovers all events with zero gaps.
3. **Database Failover Chaos:** Trigger PostgreSQL primary failover under write load and assert `RPO ≈ 0`, `RTO < 30s`, and clean PgBouncer reconnection.
4. **External Dependency Outage Chaos:** Blackhole the external Embedding API and GitHub API; verify `spec-compiler` degrades gracefully (`advisoryDegraded=true`) while deterministic verification remains 100% operational.
5. **Poison-Pill & Race Chaos:** Inject malformed Protobuf into Kafka (assert fast DLQ routing without blocking the partition); fire concurrent `PolicyUpdated` + `VerifyDiff` races (assert zero stale `PASS` approvals).
