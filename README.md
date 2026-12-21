# SpecGate — Distributed Spec Compiler, Hybrid Engineering Memory & Deterministic Verification Sidecar

SpecGate sits beside existing AI coding harnesses (Cursor, Claude Code, Codex, Antigravity) to provide:
1. **Tier 1 Local Execution Plane:** Single Go binary (`specgate-cli`) with embedded **SQLite (WAL + FTS5)**, local `stdio` MCP server, `git worktree` isolation, `--trusted-base origin/main` policy tamper checks, and `<20ms` offline verification.
2. **Tier 2 Distributed Control Plane:** Deployment-agnostic, event-driven architecture spanning **11 cloud services** (Go + Python), **HTTP/3** external edge with HTTP/2 fallback, **gRPC over HTTP/2**, **Apache Kafka (KRaft)**, **PostgreSQL 16 + `pgvector`**, **Transactional Outbox + Debezium CDC**, **Hybrid Spec Graph + Advisory Memory**, **Ed25519 Signed Attestations**, and **OpenTelemetry + Grafana Tempo + Grafana** observability.

## Documentation
* **Product & Problem:** [docs/problem.md](file:///d:/Project-l/SpecGate/docs/problem.md) · [docs/idea.md](file:///d:/Project-l/SpecGate/docs/idea.md)
* **Architecture Suite (16 Docs + 14 Diagrams):** [docs/architecture.md](file:///d:/Project-l/SpecGate/docs/architecture.md) · [docs/architecture/architecture.md](file:///d:/Project-l/SpecGate/docs/architecture/architecture.md)
* **Architecture Decision Records (12 ADRs):** [docs/adr/001-dual-tier-local-first.md](file:///d:/Project-l/SpecGate/docs/adr/001-dual-tier-local-first.md)
* **Implementation, Load & Chaos Roadmap:** [docs/implementation-roadmap.md](file:///d:/Project-l/SpecGate/docs/implementation-roadmap.md)
