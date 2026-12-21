# SpecGate Distributed System Architecture

## 1. Purpose & Architectural Philosophy

**SpecGate** is a deployment-agnostic, distributed **Spec Compiler, Hybrid Engineering Memory Engine, and Deterministic Verification Sidecar** for existing AI coding harnesses (Cursor, Claude Code, Codex, Antigravity).

SpecGate **does not** implement its own LLM coding loop or replace existing coding agents. Instead, it governs:
1. **Inputs:** Compiles scattered repository specs, ADRs, overrides, and active exceptions into a compact (`<1,500` tokens), conflict-checked **Context Contract**, enriched with deterministic Spec Graph rules and clearly labeled **`[ADVISORY]`** semantic memory lessons.
2. **Outputs:** Deterministically verifies unified Git diffs and AST constraints, enforces policy tamper protection against the trusted base branch, and produces cryptographically signed attestations bound to `(base_sha, head_sha, policy_tree_hash, contract_hash, diff_hash, verdict)`.

### Core Principles
* **Dual-Tier Local-First Independence:** Tier 1 (`specgate-cli` + embedded SQLite WAL/FTS5) performs supported offline deterministic verification in `<20ms` without requiring Kafka, PostgreSQL, or network connectivity.
* **Strict Deterministic vs. Advisory Separation:** Approved policies, Spec Graph relationships, and active exceptions drive `PASS`/`FAIL` gates. `pgvector` semantic similarity is strictly **`[ADVISORY]`** and never silently establishes policy authority.
* **Authoritative Truth in PostgreSQL, Durable Fan-Out in Kafka:** PostgreSQL 16 is the authoritative transactional database. Kafka (KRaft) carries durable domain events via a Transactional Outbox + Debezium CDC pipeline—never replacing PostgreSQL for CRUD or synchronous governance checks.
* **Deployment-Agnostic Design:** Service contracts, networking protocols, consistency semantics, and failure boundaries are independent of any specific container orchestrator or cloud provider.

---

## 2. Diagram #1 — Complete Distributed System Architecture

```mermaid
flowchart LR
    subgraph Tier1 ["Tier 1: Local Execution Plane (Offline-Capable)"]
        Agent["AI Coding Harnesses\n(Cursor / Claude Code / Codex)"]
        CLI["specgate-cli (Go)\n(CLI + stdio MCP + worktree\n+ Pre-Push / CI Gate)"]
        SQLite[("Embedded SQLite\n(.specgate/local.db\nWAL + FTS5 Cache)")]
        WebUI["Web Dashboard\n(React + TypeScript)"]
    end

    subgraph Edge ["External Edge (HTTP/3 QUIC + HTTP/2 Fallback)"]
        Proxy["Edge Reverse Proxy\n(TLS, TCP+UDP 443)"]
        GW["1. api-gateway (Go)\n(Auth, Rate Limit, HTTP->gRPC)"]
        WH["2. webhook-ingress (Go)\n(GitHub HMAC + Dedup)"]
    end

    subgraph SyncPlane ["Tier 2: Synchronous gRPC Plane (HTTP/2 + Protobuf)"]
        ID["11. identity-tenant (Go)\n(Orgs, JWT/RBAC, Quotas)"]
        VER["4. verifier (Go)\n(Diff/AST/Policy Engine)"]
        ISO["Isolated Execution Plane\n(Sandboxed Test Runner)"]
        COMP["5. spec-compiler (Python)\n(4-Tier Resolver & Budgeter)"]
        GRAPH["7. spec-graph (Go)\n(Recursive CTE Traversal)"]
        MEM["6. hybrid-memory (Python)\n(Advisory Semantic Recall)"]
        AUDIT["10. audit-attestation (Go)\n(Signed Attestations)"]
    end

    subgraph AsyncPlane ["Tier 2: Event-Driven Async Plane"]
        CDC["9. outbox-cdc\n(Debezium / Go Poller)"]
        Kafka["Apache Kafka (KRaft)\n(Tenant/Repo Partitioned)"]
        SYNC["3. repo-sync (Go)\n(GitHub App + Checks API)"]
        EMB["8. embedding-worker (Python)\n(Chunk, Dedup, pgvector Index)"]
    end

    subgraph Data ["Authoritative Storage & Observability"]
        PG[("PostgreSQL 16 + pgvector\n(Domain Tables + outbox_events\n+ Spec Graph + HNSW Vectors)")]
        EmbedAPI["External Embedding API"]
        Tempo["OpenTelemetry -> Grafana Tempo -> Grafana"]
    end

    Agent -->|"MCP stdio"| CLI
    CLI <-->|"Offline <20ms"| SQLite
    CLI -->|"HTTP/3 or HTTP/2"| Proxy
    WebUI -->|"HTTP/3 or HTTP/2"| Proxy
    Proxy --> GW
    Proxy --> WH

    GW -->|"gRPC"| ID
    GW -->|"gRPC"| VER
    GW -->|"gRPC"| COMP
    GW -->|"gRPC"| MEM
    GW -->|"gRPC"| AUDIT

    COMP -->|"gRPC"| GRAPH
    COMP -->|"gRPC (Advisory)"| MEM
    VER -.->|"Untrusted Tests"| ISO

    WH -->|"Tx: State + Outbox"| PG
    VER -->|"Tx: Scorecard + Outbox"| PG
    COMP -->|"Tx: Contract + Outbox"| PG
    GRAPH -->|"Recursive CTE"| PG
    MEM -->|"pgvector HNSW"| PG
    AUDIT -->|"Attestations"| PG
    ID -->|"Tenants/Keys"| PG

    PG -->|"WAL Logical Slot"| CDC
    CDC -->|"Domain Events"| Kafka
    Kafka --> SYNC
    Kafka --> EMB
    Kafka --> AUDIT
    Kafka --> COMP
    EMB --> EmbedAPI
    EMB -->|"Upsert Vectors"| PG

    GW -.->|"OTel Traces"| Tempo
    Kafka -.->|"Trace Headers"| Tempo
```

---

## 3. Diagram #2 — Tier 1: Local Execution Plane

```mermaid
flowchart LR
    Repo[".specgate/ in Git\n(rules, specs, lessons, exceptions)"]
    WT["git worktree\n(Isolated Feature Branch)"]
    Agent["AI Coding Agent"]

    subgraph Binary ["specgate-cli Single Go Binary"]
        MCP["stdio MCP Server\n(3 Tools)"]
        LocalVer["Local Deterministic Verifier\n(Hunk Diff + Go AST + Tamper Check)"]
        SyncMgr["Sync & Cache Manager\n(Reconcile Policy Revisions)"]
        DB[("SQLite WAL + FTS5\n(.specgate/local.db)")]
    end

    Cloud["Tier 2 Control Plane\n(Optional when Offline)"]

    Agent <-->|"get_context_contract\nverify_diff\nflag_conflict"| MCP
    Repo --> LocalVer
    WT -->|"git diff origin/main...HEAD"| LocalVer
    MCP <--> DB
    LocalVer <--> DB
    SyncMgr <--> DB
    SyncMgr -.->|"Sync when Online\n(HTTPS/HTTP3 + JWT/HMAC)"| Cloud
```

### Offline Verification Capabilities & Explicit Limitations
* **Supported Offline:** Hunk-aware diff parsing, Go AST checks, `.specgate/` guardrail rules, local time-bounded exception expiry checks (against local UTC clock), FTS5 lesson recall, and `--trusted-base origin/main` tamper checks against cached local Git refs.
* **Explicit Offline Limitations:**
  1. Cannot observe remote policy updates or newly superseded ADRs published since the last sync.
  2. Cannot observe remotely revoked exceptions before their local `expires_at`.
  3. Cannot run cloud `pgvector` cross-repo semantic recall.
  4. Offline scorecards are explicitly stamped `mode: "OFFLINE_CACHED"` with `policy_revision` and `synced_at`; authoritative CI/branch-protection gates always re-verify against `origin/main` and the latest control-plane revision.

---

## 4. Diagram #3 — Tier 2: Distributed Cloud Control Plane

```mermaid
flowchart LR
    subgraph Ingress ["Ingress & Auth Boundary"]
        GW["api-gateway (Go)"]
        WH["webhook-ingress (Go)"]
        ID["identity-tenant (Go)"]
    end

    subgraph Governance ["Authoritative Governance Core"]
        COMP["spec-compiler (Python)"]
        GRAPH["spec-graph (Go)"]
        VER["verifier (Go)"]
        AUDIT["audit-attestation (Go)"]
    end

    subgraph AsyncMemory ["Async Ingestion & Hybrid Memory"]
        CDC["outbox-cdc"]
        Kafka["Kafka (KRaft)"]
        SYNC["repo-sync (Go)"]
        EMB["embedding-worker (Python)"]
        MEM["hybrid-memory (Python)"]
    end

    PG[("PostgreSQL 16 + pgvector")]

    GW --> ID
    GW --> COMP
    GW --> VER
    GW --> MEM
    GW --> AUDIT
    COMP --> GRAPH
    COMP --> MEM

    WH --> PG
    COMP --> PG
    VER --> PG
    GRAPH --> PG
    MEM --> PG
    AUDIT --> PG
    ID --> PG

    PG --> CDC
    CDC --> Kafka
    Kafka --> SYNC
    Kafka --> EMB
    Kafka --> COMP
    Kafka --> AUDIT
    EMB --> PG
    SYNC --> PG
```

---

## 5. Diagram #14 — Service Dependency Graph

```mermaid
flowchart LR
    CLI["12. specgate-cli"] -->|"HTTP/3"| GW["1. api-gateway"]
    Web["Web Frontend"] -->|"HTTP/3"| GW
    GH["GitHub Webhooks"] -->|"HTTPS"| WH["2. webhook-ingress"]

    GW -->|"gRPC (cached JWT)"| ID["11. identity-tenant"]
    GW -->|"gRPC"| COMP["5. spec-compiler"]
    GW -->|"gRPC"| VER["4. verifier"]
    GW -->|"gRPC"| MEM["6. hybrid-memory"]
    GW -->|"gRPC"| AUDIT["10. audit-attestation"]

    COMP -->|"gRPC"| GRAPH["7. spec-graph"]
    COMP -->|"gRPC (soft timeout)"| MEM
    VER -->|"gRPC (optional)"| AUDIT

    WH -->|"Outbox -> Kafka"| SYNC["3. repo-sync"]
    SYNC -->|"Outbox -> Kafka"| COMP
    SYNC -->|"Outbox -> Kafka"| EMB["8. embedding-worker"]
    VER -->|"Outbox -> Kafka"| AUDIT
    VER -->|"Outbox -> Kafka"| SYNC
    COMP -->|"Outbox -> Kafka"| EMB
```

* **Zero circular synchronous dependencies:** Synchronous gRPC call depth is capped at **2 hops maximum** (`api-gateway → spec-compiler → spec-graph/hybrid-memory`).
* **No chatty auth RPCs:** `identity-tenant` issues short-lived Ed25519-signed JWTs containing verified `tenant_id`, `org_id`, and scopes; `api-gateway` validates signatures locally using cached JWKS keys.

---

## 6. Production Monorepo Structure

```text
SpecGate/
├── proto/                          # Canonical Protobuf v3 contracts (buf managed)
│   └── specgate/
│       ├── common/v1/              # Tenant, Hash, Error, Trace, Revision types
│       ├── identity/v1/
│       ├── compiler/v1/
│       ├── graph/v1/
│       ├── memory/v1/
│       ├── verifier/v1/
│       ├── audit/v1/
│       └── events/v1/              # Canonical Kafka event envelope & 18 payloads
├── shared/
│   ├── schemas/                    # JSON Schemas for CLI / Web / MCP parity
│   ├── constants/                  # Rule types, error codes, status enums
│   └── skill/skill.md              # Thin MCP adapter prompt for AI harnesses
├── cli/                            # 12. specgate-cli (Go + SQLite WAL/FTS5 + stdio MCP)
├── services/
│   ├── api-gateway/                # 1. Go HTTP/3->gRPC edge gateway
│   ├── webhook-ingress/            # 2. Go GitHub webhook ingress + dedup
│   ├── repo-sync/                  # 3. Go GitHub App sync + Checks API
│   ├── verifier/                   # 4. Go deterministic diff/AST/policy verifier
│   ├── spec-compiler/              # 5. Python Context Contract compiler
│   ├── hybrid-memory/              # 6. Python advisory pgvector retrieval API
│   ├── spec-graph/                 # 7. Go PostgreSQL recursive CTE graph service
│   ├── embedding-worker/           # 8. Python Kafka consumer for embeddings
│   ├── outbox-cdc/                 # 9. Debezium connector configs + Go poller fallback
│   ├── audit-attestation/          # 10. Go attestation signer & audit store
│   └── identity-tenant/            # 11. Go org/tenant/API-key/JWT service
├── migrations/                     # PostgreSQL 16 + pgvector schema-per-service SQL
├── frontend/                       # React + TypeScript dashboard
└── docs/
    ├── architecture/               # This 16-document architecture suite
    ├── adr/                        # 12 Architecture Decision Records
    └── implementation-roadmap.md   # Phased build, test, load & chaos roadmap
```
