# Observability Architecture (OpenTelemetry + Grafana Tempo + Grafana)

## 1. Focused Trace-First Observability Stack

SpecGate intentionally keeps its observability stack lean and focused:
* **Instrumentation:** **OpenTelemetry (OTel)** SDKs across all Go (`go.opentelemetry.io/otel`) and Python (`opentelemetry-sdk`) services, exporting via **OTLP/gRPC** to an OpenTelemetry Collector.
* **Trace Backend:** **Grafana Tempo** (object-storage-backed distributed trace store).
* **Visualization & Alerting:** **Grafana** querying Tempo (including Tempo's TraceQL and span-derived RED metrics where enabled).

*(Prometheus and Loki are intentionally omitted by default to minimize operational footprint.)*

---

## 2. Diagram #13 — End-to-End Distributed Tracing Propagation

```mermaid
flowchart LR
    CLI["specgate-cli / GitHub"] -->|"HTTP Header:\ntraceparent"| GW["api-gateway /\nwebhook-ingress"]
    GW -->|"gRPC Metadata:\ntraceparent"| COMP["spec-compiler /\nverifier"]
    COMP -->|"PG Span +\nstore traceparent col"| PG[("PostgreSQL\noutbox_events")]
    PG -->|"Debezium EventRouter\nCopies traceparent ->\nKafka Header"| Kafka["Kafka (KRaft)\nHeader: traceparent"]
    Kafka -->|"Consumer Extracts\nSpan Link / Child Span"| Worker["repo-sync /\nembedding-worker /\naudit-attestation"]
    Worker -->|"Outbound HTTP Span"| Ext["GitHub API /\nEmbedding API"]

    GW -.->|"OTLP/gRPC"| Col["OTel Collector\n(PII Redaction +\nTail Sampling)"]
    COMP -.->|"OTLP/gRPC"| Col
    Worker -.->|"OTLP/gRPC"| Col
    Col --> Tempo["Grafana Tempo"] --> Grafana["Grafana UI"]
```

---

## 3. Trace Context Propagation Across Every Boundary

1. **External HTTP/3 & HTTP/2:** Edge proxy and `api-gateway`/`webhook-ingress` extract or generate W3C `traceparent` + `tracestate` headers (linking `correlation_id` as a span attribute).
2. **Internal gRPC:** `otelgrpc` client/server interceptors automatically propagate `traceparent` in HTTP/2 metadata.
3. **PostgreSQL & Outbox Correlation:**
   * `pgx` (Go) and `asyncpg` (Python) OTel hooks emit child spans for every SQL query (parameterized SQL only—never raw bind values).
   * When a service writes to `outbox_events`, it explicitly stores the active span's W3C `traceparent` string in `outbox_events.traceparent`.
4. **Debezium CDC → Kafka → Consumers:**
   * Debezium's `EventRouter` SMT copies the `traceparent` column directly into the Kafka record header `traceparent`.
   * Kafka consumers (`repo-sync`, `embedding-worker`, `audit-attestation`, `spec-compiler`) extract `traceparent` from Kafka headers and create a **linked consumer span (`SpanLink` + child context)**, giving an unbroken end-to-end waterfall from the initial GitHub webhook all the way through Debezium, Kafka, `verifier`, and the final GitHub Checks API call!

---

## 4. Sampling, Retention & Sensitive-Data Redaction

* **Tail-Based Sampling (at OTel Collector):**
  * **100% sampled:** All error spans (`status=ERROR`), all `FAIL`/`POLICY_MODIFIED` verifications, all DLQ events, and slow traces (`duration > 1s`).
  * **10% head/tail sampled:** Routine `200 OK` / `PASS` traces at high volume (`10k+` repos) to control Tempo storage costs.
* **Retention:** `14 days` default in Tempo object storage (`30 days` for error/audit traces).
* **Strict Redaction:** OTel Collector processors strip `Authorization`, `X-SpecGate-Signature`, `X-Hub-Signature-256`, raw unified diffs, file source contents, and secret-like patterns before spans leave the collector.

---

## 5. Honest Operational Gaps Without Prometheus & Loki (And How Failures Are Detected Initially)

Choosing a trace-focused stack (**OTel + Tempo + Grafana**) has explicit trade-offs that must be acknowledged:
* **What Is Unavailable Without Prometheus:** Long-term host/kernel resource series (CPU, memory pressure, disk `%` on `pg_wal`, PgBouncer pool saturation, Kafka broker under-replicated partitions, exact consumer-group lag gauges).
* **What Is Unavailable Without Loki:** Ad-hoc full-text search across unstructured stdout/stderr application logs (e.g., startup panics before OTel initializes, PostgreSQL internal crash logs, Debezium JVM GC logs).
* **How Operational Failures Are Detected Initially:**
  1. **Tempo TraceQL / Span-Metrics:** Track RPC error rates, p95/p99 latencies, `verifier` fail-closed spikes, `advisoryDegraded=true` rates, and DLQ routing spans directly in Grafana.
  2. **Lightweight Health & SQL Probes:** Periodic cron/health checks running `grpc.health.v1.Health`, `pg_replication_slots` WAL lag SQL (`pg_wal_lsn_diff`), and Kafka `kafka-consumer-groups.sh --describe` lag checks.
  3. **Reconsideration Trigger:** Add Prometheus (metrics) and Loki (logs) once production exceeds ~1,000 repositories or multi-node HA database/Kafka clusters require continuous disk/WAL/lag alerting.
