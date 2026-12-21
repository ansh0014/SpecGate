# ADR-004: Apache Kafka (KRaft) vs. PostgreSQL-Backed Job Queues

## Context
SpecGate emits 18 domain events (`PullRequestUpdated`, `SpecificationUpdated`, `PolicyUpdated`, `VerificationCompleted`, `EngineeringLessonApproved`, etc.) consumed independently by 2–4 services (`repo-sync`, `spec-compiler`, `verifier`, `embedding-worker`, `audit-attestation`).

## Problem
Running slow external work (GitHub API sync, embedding API calls) synchronously causes cascading latency/outages, while naive queues struggle with multi-consumer fan-out and historical replay.

## Alternatives
1. **PostgreSQL `FOR UPDATE SKIP LOCKED` job table:** Simple for `<1,000` repos and single-consumer jobs, but awkward for multi-consumer fan-out and causes heavy `VACUUM` churn under bursty webhook loads.
2. **PostgreSQL `LISTEN/NOTIFY`:** Ephemeral; loses events on consumer restarts.
3. **Redis Streams:** Adds Redis solely as a broker with memory-bound retention.
4. **Apache Kafka (KRaft):** Durable disk-backed log, independent consumer groups, per-repository partition ordering (`tenant_id:repo_id`), replay for embedding migrations, strong backpressure.

## Decision
Use **Apache Kafka in KRaft mode** with 5 domain-grouped topics (partitioned by `tenant_id:repo_id`) for asynchronous domain events and background jobs, while keeping synchronous governance checks on gRPC.

## Rationale
Cleanly decouples bursty webhooks and slow/flaky external APIs from online verification, supports independent consumer-group fan-out, and enables full replay when upgrading embedding models.

## Trade-offs
Adds broker operational complexity and eventual consistency on async projections; requires strict consumer idempotency and DLQ handling.

## Failure Implications
Broker quorum loss delays async checks and indexing, while PostgreSQL `outbox_events` retains all committed events without data loss.

## Reconsideration Criteria
For small single-team installations (`<1,000` repos), support an optional lightweight mode using only PostgreSQL outbox polling without running Kafka.
