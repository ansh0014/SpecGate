# SpecGate — Spec, Memory & Deterministic Verification Layer for AI Coding Harnesses

SpecGate is an open-source **Spec Compiler, Hybrid Long-Term Memory Engine, and Deterministic Verification Sidecar** that sits beside any AI coding harness (Cursor, Claude Code, Codex, Antigravity).

Instead of rebuilding a coding harness, SpecGate gives your *existing* AI agents:
1. **Conflict-resolved Context Contracts** (`<1,500` tokens) compiled from repo specs & ADRs.
2. **Hybrid Long-Term Memory** (explicit **Spec Graph** + **`pgvector`** semantic recall of past bugs & postmortems).
3. **Deterministic Go Diff & AST Verification** (`PASS`/`FAIL` Confidence Scorecards with exact `file:line` violations) enforced via CLI, `git pre-push`, and GitHub Actions.

## Architecture & Design Docs
- [Problem Statement](file:///d:/Project-l/SpecGate/docs/problem.md)
- [Product Idea & Use Cases](file:///d:/Project-l/SpecGate/docs/idea.md)
- [System Architecture (HLD/LLD)](file:///d:/Project-l/SpecGate/docs/system.md)

## Monorepo Modules

| Folder | Stack | Role | Docs |
|---|---|---|---|
| `shared/` | JSON Schema + `skill.md` | Canonical contract, scorecard, conflict & memory schemas across Go, Python & `frontend/` | [shared/README.md](file:///d:/Project-l/SpecGate/shared/README.md) |
| `gateway/` | **Go** | Edge API Gateway (HMAC-SHA256 auth, Swarm secrets, proxy-aware rate limiting, Swarm routing) | [gateway/README.md](file:///d:/Project-l/SpecGate/gateway/README.md) |
| `services/verifier/` | **Go** | Deterministic unified diff, guardrail & Go AST verification engine (+ standalone `specgate` CLI) | [services/verifier/README.md](file:///d:/Project-l/SpecGate/services/verifier/README.md) |
| `services/compiler/` | **Python (FastAPI)** | Context Compiler, 4-tier conflict resolver & `pgvector` long-term memory | [services/compiler/README.md](file:///d:/Project-l/SpecGate/services/compiler/README.md) |
| `migrations/` | **PostgreSQL + `pgvector`** | Short-named reversible SQL migrations (`001_vec`, `002_spec`, `003_mem`) | [migrations/README.md](file:///d:/Project-l/SpecGate/migrations/README.md) |
| `frontend/` | Planned | Standalone personal Web Dashboard (contracts, conflicts, diff playground, memory search) | [frontend/README.md](file:///d:/Project-l/SpecGate/frontend/README.md) |
| `deploy/` | **Docker Swarm + Traefik** | DigitalOcean Swarm stack (`swarm.yml`), local dev Compose (`dev.yml`), TLS & scripts | [deploy/README.md](file:///d:/Project-l/SpecGate/deploy/README.md) |
