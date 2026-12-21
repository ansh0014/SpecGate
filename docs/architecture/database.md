# Database Architecture (PostgreSQL 16 + `pgvector` & Local SQLite)

## 1. Dual-Tier Storage Split

| Tier | Engine | Scope | Role |
|---|---|---|---|
| **Tier 1 (Local CLI / MCP)** | **SQLite 3 (WAL + FTS5)** at `.specgate/local.db` | Single developer repo | Offline `<20ms` verification cache, local Spec Graph mirror, time-bounded exception cache, FTS5 lesson search, `git worktree` task state, offline sync queue. |
| **Tier 2 (Cloud Control Plane)** | **PostgreSQL 16 + `pgvector`** | Multi-tenant, multi-repo | Authoritative transactional database for all 11 cloud services, Spec Graph recursive CTEs, `outbox_events` WAL CDC, and HNSW vector memory. |

---

## 2. Cloud PostgreSQL Schema Ownership (Strict Service Isolation)

Each service connects through **PgBouncer** (transaction pooling mode) using a dedicated PostgreSQL role restricted strictly to its own schema:

| PG Schema | Owning Service | Core Tables | Partitioning / Indexing Strategy |
|---|---|---|---|
| `identity` | `identity-tenant` | `orgs`, `tenants`, `api_keys`, `quotas` | B-tree on `(tenant_id)`, hashed API key lookup |
| `webhooks` | `webhook-ingress` | `deliveries` | Range-partitioned by `received_at` (7-day drop); PK `(delivery_id)` |
| `repos` | `repo-sync` | `repositories`, `installations`, `sync_cursors` | Unique `(tenant_id, github_repo_id)` |
| `graph` | `spec-graph` | `spec_nodes`, `spec_edges`, `policy_exceptions` | Composite `(tenant_id, repository_id, status)`, partial index `WHERE status = 'ACTIVE'` |
| `compiler` | `spec-compiler` | `contracts`, `conflicts`, `processed_events` | Composite `(tenant_id, repository_id, policy_revision DESC)` |
| `verification` | `verifier` | `scorecards`, `processed_events` | Range-partitioned monthly by `verified_at`; index `(tenant_id, repository_id, head_sha)` |
| `memory` | `hybrid-memory` / `embedding-worker` | `lessons`, `memory_chunks` (`vector(1536)`) | **HNSW index** (`vector_cosine_ops`, `m=16`, `ef_construction=64`) + `(tenant_id, repository_id, embedding_model_version)` |
| `audit` | `audit-attestation` | `attestations`, `audit_log` | Append-only monthly partitions; index `(tenant_id, head_sha, contract_hash)` |
| `public` (shared outbox per service or schema-local `outbox_events`) | All producers / `outbox-cdc` | `outbox_events` | Daily range partitions; publication `FOR TABLE outbox_events WITH (publish = 'insert')` |

---

## 3. Tier 1 Local SQLite Schema (`.specgate/local.db`)

Initialized with `PRAGMA journal_mode = WAL; PRAGMA synchronous = NORMAL; PRAGMA foreign_keys = ON;`:

```sql
CREATE TABLE cached_contracts (
    repo_key         TEXT PRIMARY KEY,
    policy_revision  INTEGER NOT NULL,
    policy_tree_hash TEXT NOT NULL,
    contract_hash    TEXT NOT NULL,
    contract_json    TEXT NOT NULL,
    synced_at        TEXT NOT NULL
);

CREATE TABLE cached_exceptions (
    exception_id TEXT PRIMARY KEY,
    rule_id      TEXT NOT NULL,
    path_glob    TEXT NOT NULL,
    expires_at   TEXT NOT NULL,     -- Evaluated against local UTC clock offline
    reason       TEXT NOT NULL
);

CREATE VIRTUAL TABLE local_lessons_fts USING fts5(
    lesson_id UNINDEXED,
    applies_to,
    title,
    content
);

CREATE TABLE worktree_tasks (
    branch_name   TEXT PRIMARY KEY,
    worktree_path TEXT NOT NULL,
    contract_hash TEXT NOT NULL,
    allowed_dirs  TEXT NOT NULL,
    created_at    TEXT NOT NULL
);

CREATE TABLE offline_sync_queue (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    kind         TEXT NOT NULL,     -- 'scorecard' | 'conflict' | 'lesson'
    payload_json TEXT NOT NULL,
    created_at   TEXT NOT NULL
);
```

---

## 4. Diagram #12 — PostgreSQL Replication, Pooling & Failover

```mermaid
flowchart LR
    subgraph Services ["Cloud Services"]
        Writers["Write Paths\n(webhook / verifier / compiler / graph)"]
        Readers["Read-Heavy Queries\n(dashboard / memory search / audit)"]
    end

    subgraph Pooling ["Connection Pooling"]
        PGB_W["PgBouncer (Write Pool)\nTransaction Mode"]
        PGB_R["PgBouncer (Read Pool)\nTransaction Mode"]
    end

    subgraph PGCluster ["PostgreSQL 16 HA Cluster"]
        Primary[("PG Primary\n(wal_level=logical\nmax_slot_wal_keep_size=10GB)")]
        SyncStandby[("PG Sync/Semi-Sync Standby\n(Streaming Replication)")]
        ReadRep[("PG Async Read Replica\n(Analytics & pgvector Reads)")]
    end

    subgraph Backup ["Durability & CDC"]
        PITR["Continuous WAL Archiving\n(Base Backup + PITR)"]
        CDC["Debezium Logical Slot\n(Primary / PG16 Failover Slot)"]
    end

    Writers --> PGB_W --> Primary
    Readers --> PGB_R --> ReadRep
    Primary -->|"Physical WAL Stream"| SyncStandby
    Primary -->|"Physical WAL Stream"| ReadRep
    Primary -->|"WAL Archive"| PITR
    Primary -->|"Logical Replication"| CDC
```

### High Availability, Failover & Backup Policy
* **Connection Pooling:** PgBouncer in `transaction` pooling mode keeps total PostgreSQL backend connections `< 200` even when 50+ stateless service replicas are running. (Debezium connects directly to Primary, bypassing PgBouncer.)
* **Replication & Failover:** Synchronous/semi-synchronous standby eliminates committed data loss on primary failure (`RPO ≈ 0`). Automated leader election promotes the standby (`RTO < 30s`).
* **Logical Slot Failover Note:** On PostgreSQL 16, logical replication slots do not automatically survive physical failover without slot synchronization (introduced natively in PG 17, or handled via failover-slot tooling / recreating the slot + running the Go Outbox Catch-Up Poller from the last committed Kafka timestamp).
* **PITR & Backups:** Daily physical base backups + continuous WAL archiving to encrypted object storage, verified with automated monthly restore drills.
