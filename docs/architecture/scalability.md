# Horizontal Scalability & Capacity Planning

## 1. Independent Scaling Axes

Every service scales independently along its actual bottleneck rather than scaling a monolith uniformly:

| Component | Primary Bottleneck | Horizontal Scaling Mechanism |
|---|---|---|
| `api-gateway` & `webhook-ingress` | TLS/HTTP3 connections, HMAC CPU | Stateless replicas behind edge proxy |
| `verifier` | Unified diff parsing, regex, Go AST CPU | Stateless gRPC replicas (`dnsrr` / L7 LB) + Kafka consumer replicas (up to 24 partitions) |
| `spec-compiler` & `spec-graph` | Compilation CPU & PG CTE reads | Stateless replicas + PgBouncer pooling + read-replica routing for read-only lookups |
| `repo-sync` | GitHub API rate limits & network I/O | Kafka consumer group replicas (1 per partition, bounded by per-installation rate-limit token bucket) |
| `embedding-worker` | External embedding API latency/RPM | Dedicated Kafka consumer group scaled independently of online RPCs |
| `PostgreSQL 16 + pgvector` | Write IOPS, connection count, HNSW RAM | PgBouncer transaction pooling, monthly table partitioning (`scorecards`, `audit_log`, `outbox_events`), read replicas for `pgvector` & dashboard queries |
| `Kafka (KRaft)` | Partition throughput & retention disk | Add brokers + increase partition counts (`12 → 24 → 48`) |

---

## 2. Noisy-Neighbor Prevention & Tenant Quotas

* **Per-Tenant Edge Rate Limits:** Token buckets keyed on verified JWT `tenant_id` (configured per plan in `identity.quotas`).
* **Per-Tenant Kafka Fairness:** Heavy tenants are bounded by per-tenant concurrency semaphores inside `repo-sync` and `embedding-worker` (e.g., max 4 concurrent embedding jobs per tenant) so one org re-indexing 5,000 docs cannot starve other tenants sharing the same partition.
* **Payload & Compute Caps:** `5 MiB` unary diff cap (`VerifyStream` capped at `25 MiB`), `100` max violations per scorecard, `1,500`-token contract cap, and strict gRPC deadlines prevent pathological diffs from starving worker pools.

---

## 3. Illustrative Capacity Planning (Explicit Assumptions — Untested Estimates)

> **Explicit Assumptions (Not Measured Benchmarks):**
> * Average active repo: `2` PRs/day, `3` pushes/PR (`6` verifications/repo/day), `1` spec/ADR change/week, `2` approved memory lessons/month (`4` chunks/lesson × `1536` float32 dims ≈ `6 KB`/vector + HNSW overhead ≈ `12 KB`/chunk).
> * Average scorecard row: `4 KB` JSONB; average outbox event: `2 KB`; 30-day active retention in hot partitions.
> * Peak-to-average burst factor: `10×` during business hours / CI storms.

| Scale Tier | Active Repos | Peak Events / sec | Concurrent Verifications (Peak) | PG Active Connections (via PgBouncer) | Hot Storage (1-Year Est.) | Embedding Calls / Day | Illustrative Compute Footprint |
|---|---|---|---|---|---|---|---|
| **Tier S** | **100** | `< 1` evt/s | `1–2` | `10–20` | `~2 GB` | `~50` | Single small PG + single-node Kafka (or Go Poller only) + 1 replica/service |
| **Tier M** | **1,000** | `~2–5` evt/s | `5–10` | `25–50` | `~20 GB` | `~500` | 1 PG Primary + 1 Standby (4 vCPU / 16 GB RAM), 3-node Kafka KRaft, 2 replicas for hot Go services |
| **Tier L** | **10,000** | `~20–50` evt/s | `40–80` | `80–150` | `~200 GB` | `~5,000` | PG Primary + Standby + 1 Read Replica (8–16 vCPU / 64 GB RAM for HNSW working set), 3 Kafka brokers (24 partitions), 4–8 `verifier` & `embedding-worker` replicas |
| **Tier XL** | **100,000** | `~200–500` evt/s | `300–600` | `150–300` (multi-pool) | `~2 TB` (partitioned) | `~50,000` | Dedicated sharded/tenant-routed PG clusters or Citus/partitioned `memory_chunks` per tenant cohort, 5–7 Kafka brokers (48+ partitions), auto-scaled stateless worker pools |

### Key Bottleneck Thresholds to Watch
1. **`pgvector` HNSW Memory Fit (~10k–100k repos):** HNSW performance degrades sharply once the index no longer fits in PostgreSQL shared buffers / OS page cache. At `100,000` repos (~`5M` chunks ≈ `60 GB` HNSW index), isolate `memory` onto a dedicated PostgreSQL read/vector instance or use `halfvec` (`float16`, 50% RAM reduction) before considering a specialized vector store.
2. **PostgreSQL Write IOPS (~50k+ repos):** Monthly partitioning on `scorecards`/`audit_log` and daily partition drops on `outbox_events` keep B-tree indexes shallow and eliminate `VACUUM` stalls.
