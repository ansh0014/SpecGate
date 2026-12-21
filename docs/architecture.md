# SpecGate Architecture Index

The full deployment-agnostic distributed system architecture for SpecGate lives under [`docs/architecture/`](file:///d:/Project-l/SpecGate/docs/architecture/architecture.md), accompanied by 12 Architecture Decision Records ([`docs/adr/`](file:///d:/Project-l/SpecGate/docs/adr/001-dual-tier-local-first.md)) and the phased [Implementation Roadmap](file:///d:/Project-l/SpecGate/docs/implementation-roadmap.md).

## Architecture Documentation Suite
* **Core & Boundaries:** [architecture.md](file:///d:/Project-l/SpecGate/docs/architecture/architecture.md) · [system.md](file:///d:/Project-l/SpecGate/docs/architecture/system.md) · [distributed-system.md](file:///d:/Project-l/SpecGate/docs/architecture/distributed-system.md)
* **Networking & RPC:** [networking.md](file:///d:/Project-l/SpecGate/docs/architecture/networking.md) · [grpc.md](file:///d:/Project-l/SpecGate/docs/architecture/grpc.md)
* **Events, Kafka, CDC & Webhooks:** [event-driven-architecture.md](file:///d:/Project-l/SpecGate/docs/architecture/event-driven-architecture.md) · [kafka.md](file:///d:/Project-l/SpecGate/docs/architecture/kafka.md) · [cdc-outbox.md](file:///d:/Project-l/SpecGate/docs/architecture/cdc-outbox.md) · [webhooks.md](file:///d:/Project-l/SpecGate/docs/architecture/webhooks.md)
* **Data, Consistency & Memory:** [database.md](file:///d:/Project-l/SpecGate/docs/architecture/database.md) · [consistency-model.md](file:///d:/Project-l/SpecGate/docs/architecture/consistency-model.md) · [hybrid-memory.md](file:///d:/Project-l/SpecGate/docs/architecture/hybrid-memory.md) · [scalability.md](file:///d:/Project-l/SpecGate/docs/architecture/scalability.md)
* **Resilience, Security & Observability:** [fault-tolerance.md](file:///d:/Project-l/SpecGate/docs/architecture/fault-tolerance.md) · [security.md](file:///d:/Project-l/SpecGate/docs/architecture/security.md) · [observability.md](file:///d:/Project-l/SpecGate/docs/architecture/observability.md)

## Architecture Decision Records (`docs/adr/`)
* [ADR-001: Dual-Tier Local-First Architecture](file:///d:/Project-l/SpecGate/docs/adr/001-dual-tier-local-first.md)
* [ADR-002: HTTP/3 at External Edge](file:///d:/Project-l/SpecGate/docs/adr/002-http3-external-edge.md)
* [ADR-003: gRPC over HTTP/2 Internally](file:///d:/Project-l/SpecGate/docs/adr/003-grpc-internal-communication.md)
* [ADR-004: Kafka (KRaft) vs. PostgreSQL Jobs](file:///d:/Project-l/SpecGate/docs/adr/004-kafka-vs-postgres-jobs.md)
* [ADR-005: Transactional Outbox](file:///d:/Project-l/SpecGate/docs/adr/005-transactional-outbox.md)
* [ADR-006: Debezium CDC vs. Polling Publisher](file:///d:/Project-l/SpecGate/docs/adr/006-debezium-cdc-vs-polling.md)
* [ADR-007: PostgreSQL 16 + `pgvector`](file:///d:/Project-l/SpecGate/docs/adr/007-postgresql-pgvector.md)
* [ADR-008: Deterministic vs. Advisory Memory](file:///d:/Project-l/SpecGate/docs/adr/008-deterministic-vs-advisory-memory.md)
* [ADR-009: Distributed Consistency Model](file:///d:/Project-l/SpecGate/docs/adr/009-distributed-consistency-model.md)
* [ADR-010: Service Boundaries (12 Services)](file:///d:/Project-l/SpecGate/docs/adr/010-service-boundaries.md)
* [ADR-011: Grafana Tempo Observability](file:///d:/Project-l/SpecGate/docs/adr/011-grafana-tempo-observability.md)
* [ADR-012: Verification Trust Model & Isolated Execution Plane](file:///d:/Project-l/SpecGate/docs/adr/012-verification-trust-model.md)
