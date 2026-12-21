# PostgreSQL Transactional Outbox & Debezium CDC

## 1. Authoritative Principle
PostgreSQL 16 is the **single authoritative transactional database**. Kafka never replaces PostgreSQL for CRUD operations or physical database replication. Events published to Kafka are **curated domain events** written intentionally to an outbox table—never raw internal table row dumps.

---

## 2. Evaluation of Three Event Publication Approaches

| Dimension | Approach A: Direct Dual-Write (App → PG + Kafka) | Approach B: Transactional Outbox + Go Polling Publisher | Approach C: Transactional Outbox + Debezium CDC (`EventRouter` SMT) |
|---|---|---|---|
| **Atomicity / Reliability** | **Broken.** App crash after PG commit loses event; crash after Kafka publish leaves phantom event. | **Guaranteed** (atomic local PG Tx). | **Guaranteed** (atomic local PG Tx + WAL stream). |
| **Latency (DB Commit → Kafka)** | ~5–20ms | 100–500ms (polling interval) | **10–50ms** (real-time WAL tailing) |
| **Operational Complexity** | Low | **Low** (lightweight Go worker, zero JVM, zero replication slot risk) | **High** (Kafka Connect JVM cluster, logical replication slot, WAL lag monitoring) |
| **DB Load at High Scale** | Low | Moderate–High (repeated `SELECT ... FOR UPDATE SKIP LOCKED` + `UPDATE` writes at 10k+ repos) | **Low** (reads sequential WAL stream; zero polling queries on tables) |
| **WAL Disk-Full Risk** | None | **None** | **Critical risk** if connector stalls without `max_slot_wal_keep_size` |
| **Verdict** | **Rejected** | **Default for Dev & 100–1,000 repos** | **Production standard at 10k–100k repos** |

**Key Architectural Win:** Approaches B and C share the **exact same `outbox_events` table schema**. Services never know whether Go polling or Debezium is reading `outbox_events`, making the transition from B → C a zero-application-code operational switch.

---

## 3. Diagram #6 — PostgreSQL Transactional Outbox & Debezium CDC Pipeline

```mermaid
flowchart LR
    subgraph ServiceTx ["Application Service (Single ACID Transaction)"]
        App["Service Handler\n(webhook-ingress / verifier /\nspec-compiler / spec-graph)"]
        DomTbl[("Domain Tables\n(contracts / scorecards /\nspec_nodes / deliveries)")]
        OutTbl[("outbox_events Table\n(id, aggregate_id, topic,\npartition_key, payload)")]
    end

    subgraph PGInternals ["PostgreSQL 16 Internals"]
        WAL["Write-Ahead Log (WAL)\nwal_level = logical\nmax_slot_wal_keep_size = 10GB"]
        Slot["Logical Replication Slot\n(pgoutput publication\nFOR TABLE outbox_events)"]
    end

    subgraph CDC ["Event Publication Layer (Swappable)"]
        Deb["Debezium PG Connector\n(Kafka Connect + EventRouter SMT)"]
        Poller["Go Outbox Poller\n(Fallback / Low-Scale Mode)"]
    end

    Kafka["Apache Kafka (KRaft)\nDomain Topics"]

    App -->|"1. BEGIN TX"| DomTbl
    App -->|"2. INSERT Outbox\n3. COMMIT TX"| OutTbl
    OutTbl -->|"WAL Record"| WAL
    WAL --> Slot
    Slot -->|"Stream LSN"| Deb
    OutTbl -.->|"Fallback: SKIP LOCKED"| Poller
    Deb -->|"Route by topic &\npartition_key"| Kafka
    Poller -.->|"Produce"| Kafka
```

---

## 4. Canonical `outbox_events` Schema

```sql
CREATE TABLE outbox_events (
    event_id           UUID        PRIMARY KEY,             -- UUIDv7
    event_type         TEXT        NOT NULL,                -- e.g. 'VerificationCompleted'
    schema_version     SMALLINT    NOT NULL DEFAULT 1,
    topic              TEXT        NOT NULL,                -- Target Kafka topic
    partition_key      TEXT        NOT NULL,                -- 'tenant_id:repository_id'
    tenant_id          UUID        NOT NULL,
    repository_id      UUID,
    aggregate_type     TEXT        NOT NULL,
    aggregate_id       UUID        NOT NULL,
    aggregate_revision BIGINT      NOT NULL,
    correlation_id     UUID        NOT NULL,
    causation_id       UUID,
    traceparent        TEXT        NOT NULL,                -- W3C trace context
    payload            BYTEA       NOT NULL,                -- Serialized Protobuf EventEnvelope
    published_at       TIMESTAMPTZ,                         -- Used by Go Poller mode; NULL in CDC mode
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
) PARTITION BY RANGE (created_at);

CREATE INDEX idx_outbox_unpublished ON outbox_events (created_at) WHERE published_at IS NULL;
```

---

## 5. Debezium Configuration, WAL Safety & Recovery

1. **PostgreSQL Publication Scoping:**
   ```sql
   CREATE PUBLICATION specgate_outbox_pub FOR TABLE outbox_events WITH (publish = 'insert');
   ```
   Publishing **only `INSERT`s on `outbox_events`** ensures Debezium never captures internal table updates, `DELETE` cleanup operations, or sensitive PII/credential tables.
2. **Debezium `EventRouter` SMT:**
   * `transforms=outbox` (`io.debezium.transforms.outbox.EventRouter`)
   * Routes each row to `topic`, sets Kafka key to `partition_key`, copies `event_id`, `event_type`, `schema_version`, `tenant_id`, and `traceparent` into Kafka headers, and emits `payload` bytes.
   * `snapshot.mode = never` (or `initial_only` on empty outbox) so connector restarts never re-snapshot historical rows.
   * Connector offsets are stored in Kafka Connect's compacted internal offset topic (`RF=3`).
3. **Outbox Cleanup (Zero Bloat):**
   * Daily time-partitioned `outbox_events` tables allow instant `DROP TABLE outbox_events_YYYY_MM_DD` after 7 days—avoiding expensive `DELETE` + `VACUUM` overhead and generating zero logical-replication `delete` events.
4. **Preventing WAL Accumulation Outages (Debezium Down):**
   * **Hard Safeguard:** Set `max_slot_wal_keep_size = 10GB` (PostgreSQL 13+) so a stalled or dead Debezium connector can **never** fill `pg_wal` and crash the primary database.
   * **Monitoring:** Alert when `pg_wal_lsn_diff(pg_current_wal_lsn(), restart_lsn)` exceeds `2 GB` or `active = false` on `pg_replication_slots`.
   * **Recovery if Slot Is Invalidated:** If `max_slot_wal_keep_size` invalidates a long-dead slot, recreate the replication slot and run a one-shot **Go Outbox Catch-Up Poller** for rows with `created_at >= last_committed_event_ts` (idempotent consumers safely absorb any overlap).
5. **Preventing Unintended Event Feedback Loops:**
   * Consumers update their own domain tables and record `event_id` in `processed_events` **without** inserting into `outbox_events` unless a *distinct downstream domain transition* occurs (e.g., `repo-sync` consumes `PullRequestUpdated` → emits `VerificationRequested`; `verifier` consumes `VerificationRequested` → emits `VerificationCompleted`; `repo-sync` consumes `VerificationCompleted` → calls GitHub Checks API and **emits nothing**).
   * Every event carries `causation_id`, and a strict DAG check in our event catalog forbids cycles.
