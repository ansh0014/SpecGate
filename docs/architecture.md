# Architecture: SpecGate (Dual-Tier Sidecar)

## 1. Architectural Philosophy (Architecture 2 — Dual-Tier)

SpecGate is a **Spec Compiler, Hybrid Engineering Memory Engine, and Deterministic Verification Sidecar** for existing AI coding harnesses (Cursor, Claude Code, Codex, Antigravity). It never runs an LLM coding loop itself.

It uses a **Dual-Tier Architecture** that combines **zero-latency local developer UX** with a **distributed multi-repo cloud backend**:

1. **Tier 1 — Local-First Engine (Go Binary + Embedded SQLite):**
   * A single Go binary (`specgate`) runs on the developer's machine and in CI.
   * Uses a local **SQLite (WAL + FTS5)** database (`.specgate/local.db`) to cache compiled Context Contracts, active Spec Graph rules, time-bounded exceptions, and `git worktree` task state.
   * Executes hunk-aware diff verification, Go AST checks, policy-tamper checks (`--trusted-base origin/main`), and local `stdio` MCP (`specgate mcp`) in **`<20ms` offline**.
2. **Tier 2 — Distributed Cloud Backend (DigitalOcean Docker Swarm + PostgreSQL 16 / `pgvector`):**
   * `Traefik v3` → **Go API Gateway (`gateway/`)** → **Go Verifier (`services/verifier/`)** + **Python Compiler & Memory (`services/compiler/`)** → **PostgreSQL 16 + `pgvector`**.
   * Provides centralized multi-repo sync, explicit **Spec Graph** (`spec_nodes`/`spec_edges`), **`pgvector` HNSW** semantic memory recall, immutable scorecard audit trails, and the **Web Dashboard (`frontend/`)**.
3. **Strict Deterministic vs. Advisory Boundary:**
   * **Hard Gates (100% Deterministic):** Repo `.specgate/` rules + Spec Graph overrides (`SUPERSEDES`, `APPLIES_TO`, `BLOCKS`) + active time-bounded exceptions (`expires_at`) + policy-tamper checks + pluggable test/checker exit codes.
   * **Advisory Hints (Probabilistic):** `pgvector` semantic recall returns clearly labeled **`[ADVISORY]`** past bug postmortems—never silently breaking a build on fuzzy vector similarity.

---

## 2. End-to-End Dual-Tier Architecture (Left-to-Right)

```mermaid
flowchart LR
    subgraph Local ["Tier 1: Local Machine / CI (Offline-Capable)"]
        Harness["AI Coding Harness\n(Cursor / Claude Code / Codex)"]
        CLI["specgate Go Binary\n(CLI + MCP stdio + worktree\n+ pre-push / PR Gate)"]
        SQLite[("Local SQLite\n(.specgate/local.db\nWAL + FTS5 Cache)")]
        WebUI["Web Dashboard\n(frontend/)"]
    end

    subgraph Edge ["Tier 2A: Edge & Security (Swarm Manager)"]
        Traefik["Traefik v3\n(HTTPS / Let's Encrypt)"]
        Gateway["Go API Gateway\n(HMAC-SHA256 + Rate Limit\n+ Swarm Secrets)"]
    end

    subgraph Core ["Tier 2B: Core Services (Overlay: specgate_net)"]
        Compiler["Python Compiler & Memory\n(FastAPI - Port 8082)"]
        Verifier["Go Verifier Service\n(HTTP :8081 + AST/Diff)"]
    end

    subgraph Data ["Tier 2C: Cloud Data & External APIs"]
        PG[("PostgreSQL 16 + pgvector\n(Contracts, Scorecards,\nSpec Graph, HNSW Vectors)")]
        EmbedAPI["Embedding Provider\n(OpenAI-Compatible API)"]
    end

    Harness -->|"MCP stdio (3 Tools)"| CLI
    CLI <-->|"Fast Offline Read/Write\n(<20ms)"| SQLite
    CLI -->|"Sync Contracts, Memory\n& Scorecards (HTTPS+HMAC)"| Traefik
    WebUI -->|"HTTPS API"| Traefik

    Traefik -->|"Internal HTTP :8080"| Gateway
    Gateway -->|"/v1/compile\n/v1/memory/*\n/v1/graph/*"| Compiler
    Gateway -->|"/v1/verify"| Verifier

    Compiler -->|"SQL + Recursive CTE\n+ Vector Cosine Search"| PG
    Compiler -->|"Generate Embeddings"| EmbedAPI
    Verifier -->|"Persist Audit Scorecards"| PG
```

---

## 3. Core Pipelines (Left-to-Right Data Flows)

### Pipeline A — Spec Compilation, Spec Graph & `pgvector` Recall

```mermaid
flowchart LR
    Sources["Repo Specs & ADRs\n(.specgate/ + Markdown\n+ Git Timestamps)"]
    Parse["Structured Parser\n(Guardrails, ACs,\nExceptions)"]
    Graph["Spec Graph (Recursive CTE)\n(SUPERSEDES / APPLIES_TO\n/ BLOCKS / Active Exceptions)"]
    Vec["pgvector HNSW Recall\n(Past Bugs & Postmortems\n[ADVISORY])"]
    Resolve["4-Tier Authority &\nUTC Recency Resolver"]
    Budget["1,500-Token Budgeter\n+ SHA-256 contractHash"]
    Cache["Sync to Local SQLite\n(.specgate/local.db)"]

    Sources --> Parse
    Parse --> Resolve
    Graph -->|"Deterministic Rules"| Resolve
    Vec -->|"Advisory Warnings"| Resolve
    Resolve --> Budget
    Budget --> Cache
```

### Pipeline B — Worktree Isolation, Tamper Check & Deterministic Verification

```mermaid
flowchart LR
    WT["Isolated git worktree\n(Feature Branch)"]
    Base["Trusted Base Policy\n(origin/main .specgate/)"]
    Diff["git diff origin/main...HEAD\n+ Optional Full .go Files"]
    Tamper["Policy Tamper Check\n(Flag .specgate/** Edits)"]
    Engine["Go Rule & AST Engine\n+ Pluggable Checkers\n(go test / pytest / semgrep)"]
    Attest["ConfidenceScorecard\n(PASS/FAIL + policyTreeHash\n+ headSha + diffHash)"]
    Gate["Release Gate\n(pre-push / GitHub Action\n+ Sync to Postgres)"]

    WT --> Diff
    Base --> Tamper
    Diff --> Tamper
    Diff --> Engine
    Tamper --> Attest
    Engine --> Attest
    Attest --> Gate
```

---

## 4. Storage Split: Local SQLite vs. Cloud PostgreSQL

| Concern | Local SQLite (`.specgate/local.db`) | Cloud PostgreSQL 16 + `pgvector` |
|---|---|---|
| **Primary Role** | Offline fast-path cache for CLI, `git pre-push`, and `specgate mcp` | Source of truth for multi-repo sync, team audit history, and Web Dashboard |
| **Concurrency Model** | Single-writer WAL mode on developer laptop | Multi-service concurrent ACID access across `verifier` (Go) and `compiler` (Python) |
| **Graph & Search** | Cached active `spec_nodes`/`spec_edges` + FTS5 local keyword search | Full Spec Graph (recursive CTEs) + `memory_chunks` (`vector(1536)` + HNSW index) |
| **When Offline** | Verifies diffs against cached `contractHash` and blocks on `CRITICAL` failures | Syncs queued scorecards & new lessons when connectivity resumes |

---

## 5. Deployment Topology (DigitalOcean + Docker Swarm)

```mermaid
flowchart LR
    Internet["Public Internet\n(Ports 80 / 443)"]
    Traefik["Traefik v3\n(Manager Node\nAuto TLS)"]

    subgraph Overlay ["Docker Swarm Overlay Network: specgate_net (Encrypted)"]
        GW["gateway\n(Go - 2 Replicas)"]
        VER["verifier\n(Go - 2 Replicas)"]
        COMP["compiler\n(Python - 1 Replica)"]
        DB[("postgres + pgvector\n(Manager Node\npg_data Volume)")]
        Sec["Swarm Secrets\n(/run/secrets/*)"]
    end

    Internet --> Traefik
    Traefik --> GW
    GW --> VER
    GW --> COMP
    VER --> DB
    COMP --> DB
    Sec -.->|"Mounted Read-Only"| GW
    Sec -.->|"Mounted Read-Only"| VER
    Sec -.->|"Mounted Read-Only"| COMP
    Sec -.->|"Mounted Read-Only"| DB
```
