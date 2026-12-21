# Apache Kafka (KRaft) Architecture

## 1. Workload Justification: Why Kafka vs. Alternatives?

| Alternative | Strengths | Why Insufficient at SpecGate's Target Multi-Tenant Scale |
|---|---|---|
| **PostgreSQL-backed Job Queue (`SKIP LOCKED`)** | Zero extra infrastructure; strong ACID transactions; great for `<1,000` repos. | Single-consumer queue semantics (poor multi-service fan-out); heavy table vacuum/bloat under high-frequency PR/webhook events; no independent consumer replay without custom log tables. |
| **PostgreSQL `LISTEN/NOTIFY`** | Sub-millisecond push; zero extra broker. | **Ephemeral / non-durable** (missed notifications during consumer restart are permanently lost); 8 KB payload limit; no partitioning or backpressure. |
| **Redis Streams** | Low latency, consumer groups. | Memory-bound retention; introduces Redis solely as a broker with weaker durability/replay guarantees than Kafka's disk-backed Raft log. |
| **Direct gRPC Fan-Out** | Simple for 1:1 calls. | Couples webhook/verification latency to slow external APIs (GitHub, OpenAI embeddings); cascading failures if one downstream consumer is down. |
| **Apache Kafka (KRaft)** | Durable disk-backed log, independent consumer-group fan-out, per-repository partition ordering, built-in replay, strong backpressure. | Justified specifically for SpecGate's **18 domain events with 2–4 independent consumers each**, bursty webhook spikes, embedding rate-limit buffering, and re-indexing replay (e.g., re-embedding all lessons after changing embedding models). |

> **Pragmatic Threshold:** Below ~1,000 repositories with a single team, a PostgreSQL outbox poller can run without Kafka. Kafka (KRaft) becomes architecturally justified once multi-consumer fan-out, embedding backfill replay, and bursty multi-tenant GitHub webhook isolation are required.

---

## 2. KRaft Topology & Cluster Guarantees

* **KRaft Mode (Zero ZooKeeper):** Runs Apache Kafka in native KRaft mode (Raft-based metadata quorum).
* **Production Quorum:** 3 combined or dedicated KRaft controllers + 3+ brokers (`replication.factor = 3`, `min.insync.replicas = 2`, producer `acks = all`, `enable.idempotence = true`).
* **Development:** 1 single-node KRaft broker (`replication.factor = 1`, `min.insync.replicas = 1`).
* **Broker Failure Recovery:** With `RF=3` and `min.insync.replicas=2`, losing 1 broker causes zero data loss and automatic leader election in seconds without halting writes. Losing 2 brokers halts writes cleanly (fail-safe CP behavior) rather than accepting un-replicated writes.

---

## 3. Topic Design, Partitioning & Retention

SpecGate uses **5 bounded domain topics** (never per-tenant or per-repository topics, which cause metadata explosion and controller degradation):

| Topic | Partition Key | Initial Partitions | Retention | Compaction |
|---|---|---|---|---|
| `specgate.repo.events.v1` | `tenant_id:repo_id` | 12 (scale to 24/48) | 7 days | Delete |
| `specgate.spec.events.v1` | `tenant_id:repo_id` | 12 | 30 days | Delete |
| `specgate.contract.events.v1` | `tenant_id:repo_id` | 12 | 14 days | Delete |
| `specgate.verification.events.v1` | `tenant_id:repo_id` | 24 (highest burst) | 14 days | Delete |
| `specgate.memory.events.v1` | `tenant_id:repo_id` | 12 | 30 days | Delete |
| `specgate.<domain>.retry.v1` | `tenant_id:repo_id` | 6 | 3 days | Delete |
| `specgate.<domain>.dlq.v1` | `tenant_id:repo_id` | 6 | 90 days | Delete |

* **Partition Key Choice (`tenant_id:repo_id`):** Guarantees that all events for a given repository (`PullRequestOpened → SpecificationUpdated → VerificationRequested → VerificationCompleted`) land in the same partition and are processed in strict causal order, while distributing different repositories evenly across partitions.
* **Noisy-Neighbor Mitigation:** Partition count exceeds max concurrent consumers per group; heavy repositories are isolated to their single partition while other partitions continue making progress.

---

## 4. Serialization, Schema Evolution & Headers

* **Serialization:** Binary **Protobuf v3** (`EventEnvelope`), giving compact wire size, strict typing across Go & Python, and backward/forward compatibility via numbered fields (never reusing deleted field numbers).
* **Kafka Headers:** Every record carries plain-text headers for zero-deserialization routing and tracing:
  * `event_id`, `event_type`, `schema_version`, `tenant_id`, `repository_id`, `traceparent`, `retry_count`.

---

## 5. Consumer Offset Management, Retries, DLQ & Replay

1. **Manual Offset Commit After Side-Effect Commit:** `enable.auto.commit = false`. Consumers commit offsets **only** after their PostgreSQL transaction (updating domain state + recording `event_id` in `processed_events`) commits.
2. **Idempotency:** Every consumer maintains a local `processed_events (event_id PRIMARY KEY, processed_at)` table (or monotonic `aggregate_revision` check). Duplicate deliveries become safe no-ops.
3. **Non-Blocking Retries + DLQ:**
   * Transient errors (DB timeout, 5xx, rate limit): exponential backoff in-memory (3 attempts, max 5s), then publish to `specgate.<domain>.retry.v1` with `retry_after` header (up to 5 delayed retries).
   * Poison pills (deserialization error, permanent 4xx, exhausted retries): route immediately to `specgate.<domain>.dlq.v1` with error stack/code headers, commit the main partition offset so **one poison message never blocks the partition**, and emit a traced error span.
4. **Consumer Lag & Backpressure:** Consumers bound `max.poll.records` (e.g., `20` for `embedding-worker`, `50` for `repo-sync`) and use `pause()`/`resume()` on assigned partitions during external API `429` backoff while keeping `poll()` heartbeats alive (avoiding spurious consumer-group rebalances).
5. **Event Replay:** Rebuilding the `pgvector` index (e.g., migrating from `text-embedding-3-small` to a new embedding model) or replaying audit projections is performed by resetting a dedicated replay consumer group's offsets to earliest or re-emitting from authoritative PostgreSQL tables.
6. **Graceful Shutdown:** On `SIGTERM`, consumers stop fetching new batches, finish in-flight messages within the shutdown grace window (`30s`), commit final offsets, and call `Close()` to trigger immediate clean rebalance.
