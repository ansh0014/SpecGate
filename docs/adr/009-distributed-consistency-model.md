# ADR-009: Distributed Consistency Model (Authoritative Revisions vs. Eventual Projections)

## Context
SpecGate combines synchronous gRPC governance checks, asynchronous Kafka event processing, and Tier 1 local SQLite caching.

## Problem
Applying eventual consistency uniformly would allow Kafka lag or stale local caches to approve a PR against an outdated specification; applying global strong consistency everywhere would crush throughput and couple online latency to external APIs.

## Alternatives
1. **Eventual consistency everywhere:** Fast, but violates release-gate correctness when policies change mid-flight.
2. **Global strong consistency everywhere:** Blocks webhooks and PR verifications on external embedding/GitHub APIs.
3. **Scoped hybrid consistency:** Strong authoritative revision checks on policies, exceptions, conflicts, and release gates; eventual consistency on semantic indexing, dashboards, and notifications.

## Decision
Enforce **Optimistic Concurrency Control (`aggregate_revision`)** and **authoritative PostgreSQL primary revision checks** on every policy mutation, exception check (`expires_at > NOW()`), conflict resolution, and release verification, while allowing eventual consistency strictly for `pgvector` indexing, analytics, and notifications.

## Rationale
Guarantees that Kafka delivery delays can never let an outdated Context Contract pass a merge gate, while keeping async pipelines fast and decoupled.

## Trade-offs
Release-gate verification requires an authoritative revision check against the primary database (or `origin/main` in CI), preventing purely disconnected cloud merges.

## Failure Implications
During a primary DB failover (`<30s`), cloud release gates fail closed (`503`) rather than approving potentially stale contracts; local CLI continues offline with explicit `OFFLINE_CACHED` labeling.

## Reconsideration Criteria
Re-evaluate read-your-writes routing if multi-region active-active writes are ever introduced.
