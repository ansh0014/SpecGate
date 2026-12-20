# Architecture: SpecGate

## 1. Architectural Philosophy

SpecGate is a **Spec Compiler, Hybrid Engineering Memory Engine, and Deterministic Verification Sidecar** designed to work *beside* existing AI coding harnesses (Cursor, Claude Code, Codex, Antigravity)—never to replace them.

### Core Architectural Principles
1. **Sidecar, Not a Coding Harness:** SpecGate never runs an LLM coding loop or edits your source files. It governs the *inputs* (conflict-resolved Context Contracts + recalled engineering memory) and *outputs* (deterministic `PASS`/`FAIL` diff verification).
2. **Local-First Fast Path + Centralized Memory Plane:**
   * The **Go CLI (`specgate`)** can verify `git diff` locally in `<20ms` against a cached `.specgate/contract.json` with zero network dependency.
   * The **Docker Swarm Backend** provides centralized compilation, cross-session **Hybrid Memory (Spec Graph + `pgvector`)**, conflict tracking, audit scorecards, and the **Web Dashboard (`frontend/`)**.
3. **Deterministic Core, Minimal Probabilistic Surface:** Only embedding generation for semantic recall calls an external AI API. Conflict precedence, Spec Graph traversal, unified diff parsing, AST analysis, and release gating are **100% deterministic**.
4. **Single-Database Simplicity:** One **PostgreSQL 16 + `pgvector`** instance holds relational state, the explicit Spec Graph (`spec_nodes`/`spec_edges`), and vector embeddings (`memory_chunks` HNSW)—avoiding separate graph or vector database infrastructure.

---

## 2. End-to-End System Architecture (Left-to-Right)

```mermaid
flowchart LR
    subgraph Clients ["1. Developer & CI Layer"]
        Harness["AI Coding Harness\n(Cursor / Claude Code / Codex)"]
        MCP["Local MCP Adapter\n(3 Tools + skill.md)"]
        CLI["Go specgate CLI\n(worktree / pre-push / PR Gate)"]
        WebUI["Web Dashboard\n(frontend/)"]
    end

    subgraph Edge ["2. Edge & Security (Swarm Manager)"]
        Traefik["Traefik v3\n(HTTPS / Let's Encrypt)"]
        Gateway["Go API Gateway\n(HMAC-SHA256 + Rate Limit)"]
    end

    subgraph Core ["3. Core Services (Private Overlay: specgate_net)"]
        Compiler["Python Compiler & Memory\n(FastAPI - Port 8082)"]
        Verifier["Go Verifier Engine\n(HTTP :8081 + AST/Diff)"]
    end

    subgraph Data ["4. Data & External APIs"]
        PG[("PostgreSQL 16 + pgvector\n(Contracts, Scorecards,\nSpec Graph, HNSW Vectors)")]
        EmbedAPI["Embedding Provider\n(OpenAI-Compatible API)"]
    end

    Harness -->|"MCP stdio/HTTP"| MCP
    MCP -->|"HTTPS + HMAC"| Traefik
    CLI -->|"Local Fast Verify\nor Remote Sync"| Traefik
    WebUI -->|"HTTPS API"| Traefik

    Traefik -->|"Internal HTTP :8080"| Gateway
    Gateway -->|"/v1/compile\n/v1/memory/*"| Compiler
    Gateway -->|"/v1/verify"| Verifier

    Compiler -->|"SQL + Recursive CTE\n+ Vector Cosine Search"| PG
    Compiler -->|"Generate Embeddings"| EmbedAPI
    Verifier -->|"Persist Audit Scorecards"| PG
```

---

## 3. Core Pipelines (Left-to-Right Data Flows)

### Pipeline A — Spec Compilation & Hybrid Memory Recall

```mermaid
flowchart LR
    Sources["Repo Specs & ADRs\n(Markdown + Git Timestamps\n+ Issue Notes)"]
    Parse["Structured Parser\n(Guardrails & ACs)"]
    Graph["Spec Graph Lookup\n(SUPERSEDES / APPLIES_TO\n/ BLOCKS Edges)"]
    Vec["pgvector Semantic Recall\n(Past Bugs & Postmortems)"]
    Resolve["4-Tier Authority &\nUTC Recency Resolver"]
    Budget["1,500-Token Budgeter\n+ SHA-256 contractHash"]
    Out["ContextContract JSON\n(READY or CONFLICT_PENDING)"]

    Sources --> Parse
    Parse --> Resolve
    Graph -->|"Deterministic Overrides"| Resolve
    Vec -->|"Relevant Past Lessons"| Resolve
    Resolve --> Budget
    Budget --> Out
```

### Pipeline B — Worktree Isolation & Deterministic Verification

```mermaid
flowchart LR
    WT["Isolated git worktree\n(Feature Branch)"]
    Diff["git diff main...HEAD\n+ Optional Full .go Files"]
    Hunk["Hunk-Aware Diff Parser\n(Exact Added Lines & Paths)"]
    Rules["Guardrail Evaluator\n(Imports, Patterns, Configs,\nRequired Paths, Allowed Dirs)"]
    AST["Go AST Analyzer\n(go/parser + go/ast)"]
    Card["ConfidenceScorecard\n(PASS / FAIL + diffHash\n+ contractHash)"]
    Gate["Release Gate\n(git pre-push / GitHub Action)"]

    WT --> Diff
    Diff --> Hunk
    Diff --> AST
    Hunk --> Rules
    Rules --> Card
    AST --> Card
    Card --> Gate
```

---

## 4. Service Boundaries & Communication Matrix

| Caller | Target | Protocol | Auth / Trust | Timeout | Failure Behavior |
|---|---|---|---|---|---|
| AI Harness | Local MCP Adapter | MCP (`stdio` / localhost) | Local process boundary | 15s | Returns structured error; never guesses |
| Local MCP / CLI / Web UI | `gateway/` (via Traefik) | HTTPS JSON | `X-SpecGate-Signature` (HMAC-SHA256) + 300s timestamp | 15s | CLI can verify locally offline against cached contract |
| `gateway/` | `services/compiler/` | Internal HTTP (`specgate_net`) | Private Swarm overlay | 15s | Returns `502`/`503` structured JSON |
| `gateway/` | `services/verifier/` | Internal HTTP (`specgate_net`) | Private Swarm overlay | 10s | Fail-closed (`503`) for remote gates |
| `services/compiler/` | PostgreSQL + `pgvector` | TCP (`asyncpg` pool) | Swarm secret `postgres_dsn` | 5s | Fail-closed on write; degraded recall warning on read |
| `services/verifier/` | PostgreSQL | TCP (`pgx/v5` pool) | Swarm secret `postgres_dsn` | 5s | Skips DB persistence only in local/CLI mode when `DATABASE_URL` is unset |

---

## 5. Hybrid Memory & Storage Architecture

All durable data lives inside **one PostgreSQL 16 (`pgvector/pgvector:pg16`)** database:

| Layer | Tables | Query Pattern | Purpose |
|---|---|---|---|
| **Contract & Audit Store** | `contracts`, `scorecards`, `conflicts` | Indexed B-tree + JSONB `CHECK` | Immutable history of compiled contracts, SHA-256 hashes, conflict resolutions, and verification scorecards. |
| **Explicit Spec Graph** | `spec_nodes`, `spec_edges` | Recursive CTE traversal | Deterministic relationships (`SUPERSEDES`, `APPLIES_TO`, `BLOCKS`, `DEPENDS_ON`) between ADRs, rules, folders, and incidents. |
| **Semantic Long-Term Memory** | `memory_chunks` | `vector(1536)` + HNSW cosine index | Fuzzy semantic recall of past bug postmortems, architectural decisions, and recurring violation patterns across chats. |

---

## 6. Deployment Topology (DigitalOcean + Docker Swarm)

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

---

## 7. Open Decisions for Next Step (Detailed System Design)

Review this architecture first—once you approve it, we will lock down the detailed system design:
1. **CLI Offline vs. Online Mode:** Should `specgate compile` also work 100% locally offline (parsing Markdown directly in Go) or always call `services/compiler`?
2. **Spec Graph Schema (`004_graph`):** Exact node types (`ADR`, `RULE`, `MODULE`, `INCIDENT`, `TASK`) and edge semantics (`SUPERSEDES`, `APPLIES_TO`, `BLOCKS`, `DEPENDS_ON`).
3. **Local MCP Transport:** Ship the Local MCP server inside the Go CLI (`specgate mcp` over `stdio`) so it's a single zero-dependency binary for Cursor / Claude Code / Antigravity?
4. **Frontend Stack (`frontend/`):** Next.js or Vite + React + Tailwind, and auth flow (single-user API key vs. login).
5. **Repo Cleanup:** Delete `forge/` now or archive it?
