# ADR-006: Debezium CDC vs. Go Outbox Polling Publisher

## Context
Once domain events are committed into PostgreSQL's `outbox_events` table (ADR-005), a relay mechanism must publish them to Kafka.

## Problem
Choosing between a simple Go polling publisher and Debezium PostgreSQL CDC involves a sharp trade-off between operational simplicity and high-throughput low-latency streaming.

## Alternatives
1. **Go Polling Publisher (`SELECT ... FOR UPDATE SKIP LOCKED`):** Lightweight binary, zero JVM, zero replication-slot WAL risk, 100–500ms latency; adds polling query/update load at high write rates (`10k+` repos).
2. **Debezium PostgreSQL CDC (`EventRouter` SMT + Kafka Connect):** Sub-50ms latency, reads sequential WAL stream with zero table polling load; adds JVM Kafka Connect cluster and WAL accumulation risk if stalled.

## Decision
Design the `outbox_events` schema to be **100% compatible with both**:
* Use **Debezium PostgreSQL CDC (`EventRouter` SMT)** with `FOR TABLE outbox_events WITH (publish = 'insert')` and **`max_slot_wal_keep_size = 10GB`** for high-scale production (`10k+` repos).
* Retain a lightweight **Go Outbox Poller** as both the low-scale default (`<1,000` repos) and the automated **catch-up fallback** if a Debezium replication slot is ever invalidated.

## Rationale
Provides sub-50ms CDC scalability without locking small deployments into heavy Kafka Connect overhead or risking primary DB crashes from runaway WAL growth.

## Trade-offs
Maintaining both Debezium connector configuration and a small Go poller adds modest maintenance surface, offset by sharing the identical `outbox_events` table and `EventEnvelope`.

## Failure Implications
If Debezium halts, `max_slot_wal_keep_size` protects PostgreSQL disk space; the Go Outbox Catch-Up Poller replays any unacknowledged rows safely into Kafka.

## Reconsideration Criteria
Drop the Go poller only if SpecGate exclusively targets managed CDC environments with guaranteed slot-failover automation.
