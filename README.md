# SpecGate — Context Compiler & Deterministic PR Gatekeeper

SpecGate bridges **Atlassian (Jira + Confluence + Forge)** and **AI coding harnesses (Claude Code, Cursor, Codex, Devin, Rovo)** using a decoupled Control Plane (Atlassian Forge) and Verification + Long-Term Memory Backend (**Go + Python + PostgreSQL/`pgvector`**, deployed on **DigitalOcean via Docker Swarm**).

## Architecture & Design Docs
- [Problem Statement](file:///d:/Project-l/SpecGate/docs/problem.md)
- [Product Idea & Positioning](file:///d:/Project-l/SpecGate/docs/idea.md)
- [System Architecture (HLD/LLD)](file:///d:/Project-l/SpecGate/docs/system.md)

## Monorepo Modules
Each module has its own documentation and starter boilerplate inside its `README.md`:

| Folder | Stack | Role | Docs |
|---|---|---|---|
| `shared/` | JSON Schema + `skill.md` | Canonical contract, scorecard, conflict & memory schemas across Go, Python & Forge | [shared/README.md](file:///d:/Project-l/SpecGate/shared/README.md) |
| `gateway/` | **Go** | Edge API Gateway (HMAC-SHA256 auth, rate limiting, Swarm overlay routing) | [gateway/README.md](file:///d:/Project-l/SpecGate/gateway/README.md) |
| `services/verifier/` | **Go** | Deterministic unified diff, guardrail & Go AST verification engine (+ CLI) | [services/verifier/README.md](file:///d:/Project-l/SpecGate/services/verifier/README.md) |
| `services/compiler/` | **Python (FastAPI)** | Two-stage Context Compiler, 4-tier conflict resolver & `pgvector` long-term memory | [services/compiler/README.md](file:///d:/Project-l/SpecGate/services/compiler/README.md) |
| `migrations/` | **PostgreSQL + `pgvector`** | Short-named reversible SQL migrations (`001_vec`, `002_spec`, `003_mem`) | [migrations/README.md](file:///d:/Project-l/SpecGate/migrations/README.md) |
| `forge/` | **Atlassian Forge (TS)** | `jira:issuePanel`, `rovo:mcp` (3 tools), Drift Triggers, `jira:workflowValidator`, TS fallback | [forge/README.md](file:///d:/Project-l/SpecGate/forge/README.md) |
| `frontend/` | Planned | Empty standalone web dashboard placeholder | [frontend/README.md](file:///d:/Project-l/SpecGate/frontend/README.md) |
| `deploy/` | **Docker Swarm + Traefik** | DigitalOcean Swarm stack, local dev Compose, TLS & deploy scripts | [deploy/README.md](file:///d:/Project-l/SpecGate/deploy/README.md) |
