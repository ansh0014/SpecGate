# Event-Driven Architecture & Domain Event Catalog

## 1. Event-Driven Design Principles

SpecGate uses **event-driven communication strictly for durable domain state transitions, independent multi-consumer fan-out, and asynchronous background processing**—never as a substitute for synchronous gRPC governance checks or PostgreSQL CRUD.

* **At-Least-Once Delivery + Idempotent Consumers:** Every event carries a globally unique `event_id` (UUIDv7) and monotonic `aggregate_revision`. Consumers track processed IDs/revisions so redelivery never causes duplicate side effects.
* **No Global Ordering Assumption:** Strict ordering is guaranteed **only within a single Kafka partition**, keyed by `tenant_id:repository_id`. Cross-repository or cross-topic ordering is never assumed.
* **Eventual Consistency Bounded Strictly Away from Merge Gates:** Async events invalidate caches, trigger indexing, and update GitHub Checks, while merge/release gates always perform authoritative PostgreSQL revision checks.

---

## 2. Diagram #5 — Kafka Event-Driven Architecture

```mermaid
flowchart LR
    subgraph Producers ["Authoritative Writers (PG Tx + Outbox)"]
        WH["webhook-ingress"]
        SYNC_P["repo-sync"]
        COMP_P["spec-compiler"]
        GRAPH_P["spec-graph"]
        VER_P["verifier"]
        MEM_P["hybrid-memory"]
    end

    Outbox["outbox-cdc\n(Debezium / Go Poller)"]

    subgraph Topics ["Kafka (KRaft) Topics — Partition Key: tenant_id:repo_id"]
        T1["specgate.repo.events.v1"]
        T2["specgate.spec.events.v1"]
        T3["specgate.contract.events.v1"]
        T4["specgate.verification.events.v1"]
        T5["specgate.memory.events.v1"]
        DLQ["specgate.*.dlq.v1"]
    end

    subgraph Consumers ["Independent Consumer Groups"]
        SYNC_C["repo-sync\n(cg.repo-sync)"]
        COMP_C["spec-compiler\n(cg.spec-compiler)"]
        VER_C["verifier\n(cg.verifier)"]
        EMB_C["embedding-worker\n(cg.embedding-worker)"]
        AUDIT_C["audit-attestation\n(cg.audit-attestation)"]
    end

    WH --> Outbox
    SYNC_P --> Outbox
    COMP_P --> Outbox
    GRAPH_P --> Outbox
    VER_P --> Outbox
    MEM_P --> Outbox

    Outbox --> T1
    Outbox --> T2
    Outbox --> T3
    Outbox --> T4
    Outbox --> T5

    T1 --> SYNC_C
    T2 --> COMP_C
    T2 --> EMB_C
    T2 --> AUDIT_C
    T3 --> EMB_C
    T3 --> AUDIT_C
    T4 --> VER_C
    T4 --> SYNC_C
    T4 --> AUDIT_C
    T4 --> EMB_C
    T5 --> EMB_C
    T5 --> COMP_C

    SYNC_C -.->|"Exhausted Retries"| DLQ
    EMB_C -.->|"Exhausted Retries"| DLQ
    VER_C -.->|"Exhausted Retries"| DLQ
```

---

## 3. Canonical Kafka Event Envelope Schema (`proto/specgate/events/v1/envelope.proto`)

```protobuf
syntax = "proto3";
package specgate.events.v1;

import "google/protobuf/timestamp.proto";

message EventEnvelope {
  string event_id = 1;                  // UUIDv7 (deduplication key)
  string event_type = 2;                // e.g. "SpecificationUpdated"
  uint32 schema_version = 3;            // Backward-compatible schema evolution
  string tenant_id = 4;                 // Verified tenant UUID
  string repository_id = 5;             // Repository UUID (empty only for org-level events)
  string aggregate_type = 6;            // "repository", "specification", "contract", "verification", "lesson"
  string aggregate_id = 7;              // Aggregate UUID
  uint64 aggregate_revision = 8;        // Monotonic per-aggregate version (OCC / stale rejection)
  string correlation_id = 9;            // End-to-end request/workflow ID
  string causation_id = 10;             // Upstream event_id that caused this event
  string traceparent = 11;              // W3C OpenTelemetry trace context
  google.protobuf.Timestamp occurred_at = 12;
  bytes payload = 13;                   // Serialized Protobuf payload for event_type
}
```

---

## 4. Complete 18-Event Producer-Consumer Matrix

| # | Domain Event | Kafka Topic | Producer | Consumers | Ordering Key |
|---|---|---|---|---|---|
| 1 | `RepositoryConnected` | `specgate.repo.events.v1` | `repo-sync` | `identity-tenant`, `spec-compiler`, `audit-attestation` | `tenant:repo` |
| 2 | `RepositoryUpdated` | `specgate.repo.events.v1` | `webhook-ingress` | `repo-sync` | `tenant:repo` |
| 3 | `PullRequestOpened` | `specgate.repo.events.v1` | `webhook-ingress` | `repo-sync` | `tenant:repo` |
| 4 | `PullRequestUpdated` | `specgate.repo.events.v1` | `webhook-ingress` | `repo-sync` | `tenant:repo` |
| 5 | `SpecificationCreated` | `specgate.spec.events.v1` | `repo-sync` | `spec-compiler`, `spec-graph`, `embedding-worker` | `tenant:repo` |
| 6 | `SpecificationUpdated` | `specgate.spec.events.v1` | `repo-sync` | `spec-compiler`, `spec-graph`, `embedding-worker` | `tenant:repo` |
| 7 | `SpecificationSuperseded` | `specgate.spec.events.v1` | `spec-graph` | `spec-compiler`, `embedding-worker`, `audit-attestation` | `tenant:repo` |
| 8 | `PolicyUpdated` | `specgate.spec.events.v1` | `spec-graph` | `spec-compiler`, `audit-attestation` | `tenant:repo` |
| 9 | `PolicyExceptionApproved` | `specgate.spec.events.v1` | `spec-graph` | `spec-compiler`, `audit-attestation` | `tenant:repo` |
| 10 | `PolicyExceptionExpired` | `specgate.spec.events.v1` | `spec-graph` | `spec-compiler`, `audit-attestation` | `tenant:repo` |
| 11 | `ContractCompiled` | `specgate.contract.events.v1` | `spec-compiler` | `audit-attestation`, `repo-sync` | `tenant:repo` |
| 12 | `ContractInvalidated` | `specgate.contract.events.v1` | `spec-compiler` | `audit-attestation`, `repo-sync` | `tenant:repo` |
| 13 | `VerificationRequested` | `specgate.verification.events.v1` | `repo-sync` | `verifier` | `tenant:repo` |
| 14 | `VerificationCompleted` | `specgate.verification.events.v1` | `verifier` | `repo-sync` (GitHub Checks), `audit-attestation`, `embedding-worker` | `tenant:repo` |
| 15 | `EngineeringLessonCreated` | `specgate.memory.events.v1` | `hybrid-memory` | `audit-attestation` | `tenant:repo` |
| 16 | `EngineeringLessonApproved` | `specgate.memory.events.v1` | `hybrid-memory` | `embedding-worker`, `spec-graph`, `audit-attestation` | `tenant:repo` |
| 17 | `MemoryIndexed` | `specgate.memory.events.v1` | `embedding-worker` | `hybrid-memory` (marks chunk searchable) | `tenant:repo` |
| 18 | `SpecGraphUpdated` | `specgate.memory.events.v1` | `spec-graph` | `spec-compiler` (invalidates affected contracts) | `tenant:repo` |
