# ADR-011: Focused Trace-First Observability (OpenTelemetry + Grafana Tempo + Grafana)

## Context
SpecGate spans synchronous HTTP/3 → gRPC calls, PostgreSQL transactions, Debezium CDC outbox relays, and asynchronous Kafka consumer pipelines.

## Problem
Debugging latency spikes, stale-contract rejections, or stuck webhook-to-Checks pipelines across 12 services without distributed trace correlation is nearly impossible, yet deploying a full metrics + logs + traces suite (Prometheus + Loki + Tempo) adds heavy initial overhead.

## Alternatives
1. **Structured stdout logs only:** Cannot trace causal flows across gRPC, Debezium outbox, and Kafka partitions.
2. **Full LGTM stack (Loki + Grafana + Tempo + Prometheus/Mimir):** Comprehensive, but heavier to operate initially.
3. **OpenTelemetry + Grafana Tempo + Grafana:** End-to-end distributed tracing across HTTP, gRPC, PG, Outbox, Debezium, and Kafka with tail sampling and PII redaction.

## Decision
Standardize on **OpenTelemetry (OTLP/gRPC) → Grafana Tempo → Grafana**, propagating W3C `traceparent` through HTTP headers, gRPC metadata, `outbox_events.traceparent`, and Kafka headers (via Debezium `EventRouter`).

## Rationale
Solves the hardest distributed-systems debugging problem (cross-service async causal correlation) with minimal operational footprint.

## Trade-offs
Does not provide long-term host/kernel metric time series (CPU, `pg_wal` disk %, exact Kafka lag gauges) or ad-hoc unstructured log search.

## Failure Implications
Initial infrastructure health (WAL lag, consumer lag, disk usage) must be monitored via lightweight SQL/CLI health probes and Tempo span-metrics until dedicated metrics/logs are added.

## Reconsideration Criteria
Add Prometheus (metrics) and Loki (logs) once production exceeds ~1,000 repositories or requires continuous automated alerting on PostgreSQL WAL size, PgBouncer saturation, and Kafka broker health.
