# System Architecture: SpecGate (Dual-Tier)

## 1. Architectural Overview

SpecGate uses a **Dual-Tier Sidecar Architecture** combining a **local-first Go binary with embedded SQLite** and a **distributed DigitalOcean Docker Swarm backend (Go + Python + PostgreSQL 16 / `pgvector`)**:

1. **Tier 1 — Local Developer & CI Plane (`specgate` Go Binary + SQLite):**
   * Runs locally on developer machines and inside GitHub Actions with zero external service dependency for verification.
   * Uses embedded **SQLite (WAL + FTS5)** at `.specgate/local.db` to cache active Context Contracts, Spec Graph rules, time-bounded exceptions, and `git worktree` task metadata.
   * Exposes a **Local MCP server (`specgate mcp` over `stdio`)** with 3 token-lean tools (`get_context_contract`, `verify_diff_against_contract`, `flag_context_conflict`) for Cursor, Claude Code, Codex, and Antigravity.
   * Enforces **policy tamper protection** (`--trusted-base origin/main`) by reading `.specgate/` rules from the trusted base branch and flagging any PR diff that modifies `.specgate/**`.
2. **Tier 2 — Cloud Governance & Memory Plane (DigitalOcean Docker Swarm):**
   * **Edge Gateway (`gateway/` — Go):** Behind Traefik v3 HTTPS. Handles HMAC-SHA256 verification, Docker Swarm secrets (`/run/secrets/*`), proxy-aware per-tenant/IP rate limiting (`X-Tenant-Id` / `X-Forwarded-For`), and private overlay routing (`specgate_net`).
   * **Verification Service (`services/verifier/` — Go):** Stateless HTTP worker (`:8081`) sharing `internal/engine` with the Go CLI. Evaluates hunk-aware unified diffs, guardrail rules, Go AST checks, and persists scorecards to PostgreSQL.
   * **Compiler & Hybrid Memory Service (`services/compiler/` — Python / FastAPI):** Parses Markdown specs/ADRs, resolves the 4-tier authority & UTC recency hierarchy, traverses the explicit **Spec Graph** (`spec_nodes`/`spec_edges`), recalls **`[ADVISORY]`** past bug postmortems via **`pgvector` HNSW**, and enforces the 1,500-token contract cap.
   * **Web Dashboard (`frontend/`):** Standalone UI for managing contracts, resolving conflicts, approving time-bounded exceptions, testing diffs in a live playground, and exploring the Spec Graph + `pgvector` memory.

---

## 2. Component Responsibilities

| Component | Stack | Runtime Location | Responsibility |
|---|---|---|---|
| `shared/` | JSON Schema + `skill.md` | Monorepo | Canonical `contract`, `scorecard`, `conflict`, `memory`, and `graph` schemas across Go, Python, and `frontend/`. |
| `services/verifier/cmd/cli` | Go + SQLite (WAL/FTS5) | Local laptop & CI | `init`, `compile`, `verify` (`--trusted-base`), `mcp` (`stdio`), `worktree`, `remember`; offline `<20ms` verification cache. |
| `gateway/` | Go (`net/http`) | Swarm (2 replicas) | Public HTTPS entry point (via Traefik): HMAC-SHA256, rate limiting, routing to `verifier` and `compiler`. |
| `services/verifier/` | Go (`cmd/server`) | Swarm (2 replicas) | Remote deterministic diff/AST verification & PostgreSQL scorecard audit persistence. |
| `services/compiler/` | Python (FastAPI) | Swarm (1 replica) | Spec compilation, 4-tier conflict resolution, Spec Graph CTE traversal, `pgvector` embedding/recall. |
| `migrations/` | PostgreSQL + `pgvector` | Swarm Manager DB | Reversible SQL migrations: `001_vec`, `002_spec`, `003_mem`, `004_graph`. |
| `frontend/` | Web Dashboard | Static / Swarm | Contracts, conflicts, time-bounded exceptions, live diff playground, Spec Graph + memory search. |
| `deploy/` | Docker Swarm + Traefik | DigitalOcean | `swarm.yml`, `dev.yml`, Traefik Let's Encrypt TLS, secrets init & migration scripts. |

---

## 3. Data Model & Hybrid Memory (`PostgreSQL 16 + pgvector` + Local SQLite)

### PostgreSQL Cloud Schema (`migrations/`)
* **`001_vec`:** Enables `vector` (`pgvector`) and `pgcrypto`.
* **`002_spec`:** `contracts`, `scorecards`, and `conflicts` tables with JSONB `CHECK` constraints and SHA-256 hashes.
* **`003_mem`:** `memory_chunks` (`vector(1536)` + HNSW cosine index) for **`[ADVISORY]`** semantic recall of past bugs and postmortems.
* **`004_graph`:**
  * `spec_nodes (id, tenant_id, repo, node_type, ref, status, payload JSONB, expires_at TIMESTAMPTZ, created_at, updated_at)` — supports `ADR`, `RULE`, `MODULE`, `LESSON`, and `EXCEPTION`.
  * `spec_edges (id, tenant_id, from_node_id, to_node_id, edge_type, created_at)` — supports `SUPERSEDES`, `APPLIES_TO`, `BLOCKS`, and `DEPENDS_ON`.

### Local SQLite Cache (`.specgate/local.db`)
* Mirrors active repo contracts, resolved rules, active exceptions, and local worktree bindings in SQLite WAL mode with FTS5 full-text search so `specgate verify` and `specgate mcp` work offline in milliseconds.

---

## 4. Deterministic Verification, Tamper Protection & Attestation

1. **4-Tier Authority & Recency Hierarchy:**
   * **Tier 1 (Highest):** Explicit human conflict resolutions, locked overrides, and active time-bounded exceptions (`expires_at > NOW()`).
   * **Tier 2:** Security rules and high-severity incident lessons linked via `APPLIES_TO` / `BLOCKS` edges.
   * **Tier 3:** Task specs and recent PR notes ordered by UTC timestamp / Git commit time.
   * **Tier 4 (Baseline):** Repository ADRs (`docs/adr/*.md`).
2. **Policy Tamper Protection:**
   * In CI (`specgate verify --trusted-base origin/main`), rules are loaded strictly from `origin/main:.specgate/`, never from the unreviewed PR branch.
   * Any diff modifying `.specgate/**` sets `policyModified: true` and requires human `CODEOWNERS` review.
3. **Cryptographic Attestation Binding:**
   * Every `ConfidenceScorecard` binds `baseSha`, `headSha`, `policyTreeHash`, `contractHash`, `diffHash`, `verdict`, and `engine` so stale or mismatched approvals cannot pass the gate.
4. **Deterministic vs. Advisory Separation:**
   * Spec Graph rules + diff/AST/pluggable checker results control `PASS`/`FAIL`.
   * `pgvector` semantic matches are returned separately as `advisoryLessons[]` and never cause silent false-positive build failures.

---

## 5. Deployment & Security Boundaries

* **Network Isolation:** Only `traefik` binds public ports `80`/`443` on DigitalOcean. `gateway`, `verifier`, `compiler`, and `postgres` communicate strictly on the encrypted Swarm overlay network (`specgate_net`).
* **Secrets:** Production secrets (`specgate_hmac_secret`, `postgres_password`, `postgres_dsn`, `embedding_api_key`) are mounted read-only via Docker Swarm secrets (`/run/secrets/*`) with env fallback in `deploy/dev.yml`.
* **Request Integrity:** External calls to `gateway/` require valid `X-SpecGate-Signature` (HMAC-SHA256) and `X-SpecGate-Timestamp` (300-second replay window), plus per-tenant/IP rate limiting (`120 req/min`).
