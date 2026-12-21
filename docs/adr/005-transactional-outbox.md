# ADR-005: Transactional Outbox Pattern for Reliable Event Publication

## Context
Services (`webhook-ingress`, `repo-sync`, `spec-compiler`, `spec-graph`, `verifier`, `hybrid-memory`) must atomically persist state changes in PostgreSQL and publish corresponding domain events to Kafka.

## Problem
Publishing directly to Kafka inside an HTTP/gRPC handler creates the **dual-write problem**: a crash between the PostgreSQL commit and Kafka publish silently loses events, while publishing before commit emits phantom events on rollback.

## Alternatives
1. **Direct dual-write (App → PG + Kafka):** Unacceptable silent data inconsistency.
2. **Two-Phase Commit (XA):** Unsupported by Kafka and severely degrades latency/availability.
3. **Transactional Outbox (`outbox_events` table):** Service writes domain tables + `outbox_events` row in the same local ACID PostgreSQL transaction.

## Decision
Mandate the **Transactional Outbox** pattern across all event-producing services using a standardized daily-partitioned `outbox_events` schema carrying `event_id`, `topic`, `partition_key`, `aggregate_revision`, `traceparent`, and serialized Protobuf `payload`.

## Rationale
Guarantees atomicity between database state and emitted domain events using standard PostgreSQL transactions, with zero distributed lock overhead.

## Trade-offs
Delivers **at-least-once** (not strictly once) semantics, requiring idempotent consumers (`processed_events` / `aggregate_revision` checks).

## Failure Implications
If the event publisher stalls, `outbox_events` safely buffers rows on disk until publication resumes; daily range partitions allow instant cleanup via `DROP TABLE` without `VACUUM` bloat.

## Reconsideration Criteria
None—transactional outbox is a foundational correctness invariant whenever PostgreSQL and Kafka coexist.
