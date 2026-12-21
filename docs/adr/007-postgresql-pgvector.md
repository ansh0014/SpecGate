# ADR-007: PostgreSQL 16 + `pgvector` as Unified Authoritative Database

## Context
SpecGate requires ACID relational storage (contracts, scorecards, conflicts, attestations, outbox), directed graph traversal (`SUPERSEDES`, `APPLIES_TO`, `BLOCKS`, `DEPENDS_ON`), and vector similarity search for past engineering lessons.

## Problem
Running three separate databases (PostgreSQL + Neo4j + a standalone vector DB) introduces multi-database consistency failures, triple operational overhead, and broken transactional boundaries.

## Alternatives
1. **PostgreSQL + Neo4j + Pinecone/Qdrant:** Strongest specialized engines, but severe distributed synchronization and operational complexity.
2. **PostgreSQL 16 + `pgvector` (HNSW) + Recursive CTEs:** Single ACID engine with Row-Level Security (RLS), native logical replication, monthly table partitioning, recursive graph queries, and HNSW cosine similarity.

## Decision
Use **PostgreSQL 16 with `pgvector`** as the single authoritative cloud database, paired with PgBouncer transaction pooling and schema-per-service role isolation.

## Rationale
Eliminates cross-database sync bugs, guarantees strict tenant isolation via PostgreSQL RLS across both relational and vector rows, and handles SpecGate's Spec Graph and HNSW memory workloads cleanly up to `10k+` repositories.

## Trade-offs
At extreme vector scale (`100k+` repos / `>5M` chunks), HNSW RAM requirements compete with transactional buffer cache, requiring read-replica isolation or `halfvec` (`float16`).

## Failure Implications
Primary failure triggers synchronous standby promotion (`RTO < 30s`, `RPO ≈ 0`); read-heavy `pgvector` queries are routed to read replicas to protect write latency.

## Reconsideration Criteria
Introduce a dedicated vector database or graph engine **only** when measured benchmarks show `pgvector` HNSW p95 latency exceeding `150ms` or recursive CTEs exceeding `50ms` after proper indexing, `halfvec`, and read-replica isolation.
