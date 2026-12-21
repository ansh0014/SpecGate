# ADR-010: Service Boundaries (12 Separated Services with Anti-Monolith Guardrails)

## Context
SpecGate encompasses 12 distinct capabilities across Go, Python, local SQLite, gRPC, Kafka, Debezium CDC, and cryptographic signing.

## Problem
Over-consolidating mixes CPU-bound diff verification, slow external embedding APIs, sensitive signing keys, and bursty webhooks into one failure domain; naive over-splitting creates chatty synchronous RPC chains (a distributed monolith).

## Alternatives
1. **Single monolith:** Simple initially, but mixes Go AST/CLI performance, Python ML/embedding libraries, and privileged signing keys in one runtime.
2. **12 services with unrestricted cross-DB reads & deep RPC chains:** Distributed monolith.
3. **12 cleanly separated services with strict schema ownership, max 2-hop sync gRPC depth, cached JWT auth, and async Kafka fan-out.**

## Decision
Separate SpecGate into **11 cloud services** (`api-gateway`, `webhook-ingress`, `repo-sync`, `verifier`, `spec-compiler`, `hybrid-memory`, `spec-graph`, `embedding-worker`, `outbox-cdc`, `audit-attestation`, `identity-tenant`) plus **1 Tier 1 local binary** (`specgate-cli`), governed by strict anti-monolith rules:
* Each service owns its own PostgreSQL schema and DB role.
* Synchronous gRPC chains never exceed 2 hops.
* `api-gateway` validates Ed25519 JWTs locally via cached JWKS (no per-request auth hop to `identity-tenant`).
* All third-party I/O (GitHub API, Embedding API) runs asynchronously behind Kafka.

## Rationale
Isolates distinct failure domains (webhooks, embeddings, signing keys, untrusted test execution) and allows independent horizontal scaling along each workload's real bottleneck.

## Trade-offs
Higher service count increases contract management and observability discipline (mitigated by `buf`-governed Protobuf schemas and end-to-end OpenTelemetry tracing).

## Failure Implications
Failure of `embedding-worker`, `hybrid-memory`, or `repo-sync` cannot crash or block `verifier` or `api-gateway`.

## Reconsideration Criteria
If operational overhead outweighs scaling isolation for smaller teams, co-locate compatible Go services (`api-gateway` + `webhook-ingress`, or `spec-graph` + `audit-attestation`) behind identical Protobuf interfaces without rewriting business logic.
