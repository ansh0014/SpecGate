# `frontend/` — Standalone Web Dashboard (Planned)

## What This Folder Does
`frontend/` is intentionally kept empty (`.gitkeep`) for now.

When implemented later, it will serve as the standalone team dashboard talking to `gateway/` (`/api/v1/*`) for:
- Cross-repo guardrail analytics and violation trends (from PostgreSQL `scorecards`).
- Long-term memory browser & semantic search UI over indexed ADRs and JSM incidents (`pgvector`).
- Multi-tenant API key & webhook management.

*(During the initial release, all in-ticket UI lives natively inside Jira via `forge/src/ui/`.)*
