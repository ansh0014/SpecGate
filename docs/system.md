# System Architecture: SpecGate

## 1. Architectural Overview

SpecGate is a **Jira-free, Git-native Spec Compiler, Hybrid Memory Engine, and Deterministic Verification Sidecar** built with **Go + Python + PostgreSQL (`pgvector`)** and deployed on **DigitalOcean via Docker Swarm**.

It does **not** run its own LLM coding loop; instead, it connects to existing AI coding harnesses (Cursor, Claude Code, Codex, Antigravity) through **Local MCP**, a **Go CLI (`specgate`)**, **GitHub Actions**, and a standalone **Web Dashboard (`frontend/`)**:

1. **Client & Developer Layer:**
   * **Go CLI (`services/verifier/cmd/cli`):** Local deterministic diff/AST checks, `git pre-push` gating, GitHub Actions PR gate, and optional `git worktree` task isolation.
   * **Local MCP Server (thin adapter + `shared/skill/skill.md`):** Exposes 3 token-lean MCP tools (`get_context_contract`, `verify_diff_against_contract`, `flag_context_conflict`) to any MCP-compatible AI coding harness.
   * **Web Dashboard (`frontend/`):** Visual UI for compiling contracts, resolving spec conflicts, testing diffs in a live playground, and searching long-term memory.
2. **Edge Gateway (`gateway/` — Go):** Single public entry point behind Traefik HTTPS on DigitalOcean. Enforces HMAC-SHA256 / API-key authentication, per-tenant/IP rate limiting (`X-Tenant-Id` / `X-Forwarded-For`), and routes traffic over the private Docker Swarm overlay network (`specgate_net`).
3. **Verification Service (`services/verifier/` — Go):** Stateless deterministic engine that parses unified Git diffs (hunk-aware added/removed lines) and full `.go` files (`go/parser` + `go/ast`), evaluates all guardrail rules, persists audit scorecards to PostgreSQL, and outputs `ConfidenceScorecard` JSON.
4. **Compiler & Hybrid Memory Service (`services/compiler/` — Python / FastAPI):** Parses Markdown specs, ADRs, and GitHub issue notes, resolves collisions via the 4-tier authority & recency hierarchy, enforces the 1,500-token contract budget, and manages **Hybrid Long-Term Memory** (explicit **Spec Graph** + **`pgvector`** semantic embeddings).
5. **Data Plane (`PostgreSQL 16 + pgvector`):** Single database storing `contracts`, `scorecards`, `conflicts`, `spec_nodes` / `spec_edges` (Spec Graph), and `memory_chunks` (`vector(1536)` + HNSW index).

---

## 2. High-Level Design (HLD)

```mermaid
flowchart TB
    subgraph DevEnv [Developer Machine / CI]
        Harness[AI Coding Harness - Cursor / Claude Code / Codex]
        LocalMCP[Local MCP Adapter + skill.md]
        CLI[Go specgate CLI - pre-push / git worktree / GitHub Action]
        WebUI[Web Dashboard - frontend/]
    end

    subgraph Swarm [DigitalOcean Docker Swarm - Private Overlay specgate_net]
        Traefik[Traefik v3 - HTTPS / TLS]
        Gateway[gateway/ - Go API Gateway - HMAC & Rate Limit]
        Verifier[services/verifier/ - Go Diff, Guardrail & AST Engine]
        Compiler[services/compiler/ - Python FastAPI Compiler & Memory]
        Postgres[(PostgreSQL 16 + pgvector)]
    end

    Harness -->|3 MCP Tools| LocalMCP
    LocalMCP -->|HTTPS + HMAC| Traefik
    CLI -->|Local Verify or Remote Sync| Traefik
    WebUI -->|HTTPS API| Traefik

    Traefik --> Gateway
    Gateway -->|/v1/verify| Verifier
    Gateway -->|/v1/compile & /v1/memory/*| Compiler

    Verifier -->|Persist Scorecards| Postgres
    Compiler -->|Contracts, Conflicts, Spec Graph & pgvector| Postgres
```

### Component Responsibilities

| Component | Stack | Responsibility |
|---|---|---|
| `shared/` | JSON Schema + `skill.md` | Canonical `contract`, `scorecard`, `conflict`, and `memory` schemas shared across Go, Python, and `frontend/`. |
| `gateway/` | Go (`net/http`) | Public API gateway: HMAC-SHA256 verification, Docker Swarm secrets (`/run/secrets/*`), proxy-aware rate limiting, routing to `verifier` and `compiler`. |
| `services/verifier/` | Go (`cmd/server` + `cmd/cli`) | Hunk-aware unified Git diff parser, deterministic guardrail engine (`FORBID_IMPORT`, `FORBID_PATTERN`, `FORBID_CONFIG`, `REQUIRE_PATH`, `REQUIRE_TEST`, `ALLOWED_DIRS`), Go AST analyzer, scorecard DB persistence. |
| `services/compiler/` | Python (FastAPI) | Markdown/spec extraction, 4-tier conflict resolver, 1,500-token budgeter, Spec Graph traversal, and `pgvector` embedding/recall pipeline. |
| `migrations/` | PostgreSQL + `pgvector` | Short-named reversible SQL migrations (`001_vec`, `002_spec`, `003_mem`, plus upcoming Spec Graph migration). |
| `frontend/` | Web UI (Planned) | Standalone personal dashboard for contracts, conflicts, live diff playground, scorecard history, and memory search. |
| `deploy/` | Docker Swarm + Traefik | DigitalOcean Swarm stack (`swarm.yml`), local dev Compose (`dev.yml`), Let's Encrypt TLS, and deploy/migration scripts. |

---

## 3. Low-Level Design (LLD)

```mermaid
sequenceDiagram
    actor Dev as Developer
    participant CLI as specgate CLI / Web UI
    participant GW as Go Gateway
    participant Comp as Python Compiler & Memory
    participant DB as Postgres + pgvector
    actor Agent as AI Coding Agent
    participant MCP as Local MCP
    participant Ver as Go Verifier

    Note over Dev,DB: Stage 1 & 2 - Compile Specs & Recall Long-Term Memory
    Dev->>CLI: Compile task specs (Markdown ADRs + Issue notes)
    CLI->>GW: POST /api/v1/compile (HMAC-signed)
    GW->>Comp: POST /v1/compile
    Comp->>DB: Query Spec Graph edges & pgvector memory_chunks
    DB-->>Comp: Relevant overrides & past bug postmortems
    Comp->>Comp: Resolve 4-tier hierarchy, detect conflicts, hash (<1500 tokens)
    Comp->>DB: Persist contract + conflicts
    Comp-->>CLI: ContextContract (READY or CONFLICT_PENDING)

    Note over Agent,Ver: Stage 3 & 4 - Constrain Agent & Deterministically Verify Diff
    Agent->>MCP: get_context_contract(taskId)
    MCP-->>Agent: Compact ContextContract (Guardrails + ACs + Recalled Warnings)

    Agent->>Agent: Edit code in isolated git worktree branch

    Agent->>MCP: verify_diff_against_contract(contract, gitDiff, commitSha)
    MCP->>GW: POST /api/v1/verify (HMAC-signed)
    GW->>Ver: POST /v1/verify
    Ver->>Ver: Parse unified diff + evaluate guardrails + optional Go AST
    Ver->>DB: Persist ConfidenceScorecard (bound to contractHash + commitSha + diffHash)
    Ver-->>Agent: ConfidenceScorecard (PASS / FAIL + file:line violations)

    Note over Dev,Ver: Release Gate (git pre-push / GitHub Action)
    Dev->>CLI: git push / Open PR
    CLI->>Ver: Verify git diff main...HEAD against locked contractHash
    alt Verdict == PASS && contractHash matches
        CLI-->>Dev: Allow push / Merge PR
    else Verdict == FAIL or STALE
        CLI-->>Dev: Block push / Fail PR check with file:line violations
    end
```

---

## 4. Data Model & Hybrid Memory (`PostgreSQL 16 + pgvector`)

All durable state lives in a single PostgreSQL 16 instance with `pgvector`:
* **`contracts` (`002_spec`):** Compiled contracts (`contract_hash`, `source_fingerprint`, `status`: `READY` | `STALE` | `CONFLICT_PENDING`, JSONB payload).
* **`scorecards` (`002_spec`):** Deterministic audit results (`verdict`: `PASS` | `FAIL` | `INVALIDATED`, `contract_hash`, `commit_sha`, `diff_hash`, `engine`, violation counts, JSONB payload).
* **`conflicts` (`002_spec`):** Open and human-resolved specification contradictions.
* **`memory_chunks` (`003_mem`):** Long-term engineering lessons (`ADR`, `INCIDENT`, `VIOLATION`, notes) with `vector(1536)` embeddings and an **HNSW** cosine-similarity index for fuzzy recall.
* **`spec_nodes` & `spec_edges` (Spec Graph — planned `004_graph`):** Explicit relational graph edges (`SUPERSEDES`, `APPLIES_TO`, `BLOCKS`, `DEPENDS_ON`) for deterministic override and module-scope traversal.

---

## 5. Deterministic 4-Tier Authority & Recency Hierarchy

When extracting rules across multiple repo and memory sources, SpecGate resolves collisions deterministically:
1. **Tier 1 (Highest):** Explicit human conflict resolutions and locked rules saved in SpecGate.
2. **Tier 2:** Active security/incident rules and recalled high-severity postmortems.
3. **Tier 3:** Current task spec, PR notes, and recent comments—ordered strictly by **UTC timestamp / Git commit time** (newest overrides older on direct collisions).
4. **Tier 4 (Baseline):** Repository-wide ADRs (`docs/adr/*.md`) and architectural guidelines.

---

## 6. Deployment & Security Boundaries (DigitalOcean + Docker Swarm)

* **Network Isolation:** Only `traefik` exposes ports `80`/`443` publicly on DigitalOcean. `gateway`, `verifier`, `compiler`, and `postgres` communicate strictly over the private Swarm overlay network (`specgate_net`).
* **Secrets Management:** Production secrets (`specgate_hmac_secret`, `postgres_password`, `postgres_dsn`, `embedding_api_key`) are injected as Docker Swarm secrets (`/run/secrets/*`) with env var fallback for local development (`deploy/dev.yml`).
* **Request Integrity:** Every external request to `gateway/` is authenticated with `X-SpecGate-Signature` (HMAC-SHA256) and `X-SpecGate-Timestamp` (300-second freshness window), plus per-tenant/IP rate limiting (`120 req/min`) keyed on `X-Tenant-Id` / `X-Forwarded-For`.
