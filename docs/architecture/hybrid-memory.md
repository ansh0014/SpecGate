# Hybrid Engineering Memory Architecture

## 1. Core Rule: Authority vs. Similarity

**Semantic similarity (`pgvector`) must NEVER automatically establish engineering authority or create mandatory policy.**

SpecGate physically and logically separates memory into two distinct planes stored inside PostgreSQL 16 + `pgvector`:

| Plane | Owning Service | Storage & Query | Governance Role |
|---|---|---|---|
| **Deterministic Knowledge (Spec Graph)** | `spec-graph` (Go) | `graph.spec_nodes`, `graph.spec_edges`, `graph.policy_exceptions` (PostgreSQL **Recursive CTEs**) | **Authoritative Hard Gate** — drives `PASS`/`FAIL`, overrides, module scoping, and exceptions. |
| **Semantic Knowledge (Advisory Memory)** | `hybrid-memory` + `embedding-worker` (Python) | `memory.lessons`, `memory.memory_chunks` (**`pgvector` HNSW cosine index**) | **`[ADVISORY]` Context Only** — surfaces past bugs, postmortems, and failed approaches; must be explicitly promoted by a human to become a deterministic rule. |

---

## 2. Explicit Spec Graph Semantics (`spec-graph`)

Four directed edge types model exact engineering relationships:
* **`SUPERSEDES`:** Node B explicitly replaces Node A (e.g., `ADR-014 —SUPERSEDES→ ADR-003`). Recursive CTE traversal excludes any node with an active incoming `SUPERSEDES` edge.
* **`APPLIES_TO`:** Scopes a rule or approved lesson to a path glob or module node (e.g., `RULE-09 —APPLIES_TO→ gateway/internal/middleware/**`).
* **`BLOCKS`:** Links an active security incident or invariant violation directly to a forbidden pattern/module.
* **`DEPENDS_ON`:** Models service/module dependencies so changes in an upstream contract surface impacted downstream rules.

### Recursive CTE Traversal Pattern
```sql
WITH RECURSIVE superseded AS (
    SELECT to_node_id AS node_id
      FROM graph.spec_edges
     WHERE tenant_id = $1 AND edge_type = 'SUPERSEDES'
),
active_nodes AS (
    SELECT n.*
      FROM graph.spec_nodes n
     WHERE n.tenant_id = $1
       AND n.repository_id = $2
       AND n.status = 'ACTIVE'
       AND (n.expires_at IS NULL OR n.expires_at > NOW())
       AND n.id NOT IN (SELECT node_id FROM superseded)
)
SELECT * FROM active_nodes;
```
Cycle detection (`CYCLE` clause in PostgreSQL 14+) prevents infinite recursion if a malformed `SUPERSEDES` or `DEPENDS_ON` cycle is attempted—and `spec-graph` rejects cyclic writes at insertion time.

---

## 3. Diagram #10 — Hybrid Memory Ingestion & Retrieval

```mermaid
flowchart LR
    subgraph Ingestion ["Async Semantic Indexing Pipeline"]
        Lesson["Human Creates & Approves Lesson\n(hybrid-memory)"]
        Outbox["PG Tx: status=APPROVED\n+ Outbox(EngineeringLessonApproved)"]
        Kafka["Kafka: specgate.memory.events.v1"]
        Worker["embedding-worker (Python)\n1. Content Hash Dedup\n2. Token Chunker (400/50)\n3. External Embedding API"]
        VecDB[("PostgreSQL pgvector\nmemory_chunks (HNSW)\n+ embedding_model_version")]
    end

    subgraph Retrieval ["Hybrid Retrieval During Compilation"]
        Query["spec-compiler\n(repo_id, touched_paths, task_summary)"]
        GraphSvc["spec-graph (Go)\nRecursive CTE (Deterministic)"]
        MemSvc["hybrid-memory (Python)\nTenant-Filtered HNSW Cosine\n(150ms Soft Timeout)"]
        Contract["ContextContract\n- guardrails[] (Hard Gate)\n- advisoryLessons[] ([ADVISORY])"]
    end

    Lesson --> Outbox --> Kafka --> Worker --> VecDB
    Query --> GraphSvc --> Contract
    Query --> MemSvc
    VecDB --> MemSvc --> Contract
```

---

## 4. Lifecycle, Versioning, Deduplication & Tenant Isolation

1. **Human Approval Gate (Anti-Pollution):** Lessons created automatically from PR failures or agent flags start in `status = 'DRAFT'`. Only `status = 'APPROVED'` lessons are embedded by `embedding-worker` and returned in retrieval—preventing unverified hallucinations from poisoning long-term memory.
2. **Content Deduplication:** `memory_chunks` stores `content_sha256` with a unique constraint on `(tenant_id, repository_id, content_sha256, embedding_model_version)`, eliminating redundant external embedding API charges on unchanged files.
3. **Embedding Version Management:** Every row stores `embedding_model_version` (e.g., `text-embedding-3-small:v1`). Migrating to a new model runs a background Kafka replay writing `v2` rows alongside `v1`, then atomically flips the query filter to `v2` and drops `v1`—zero downtime.
4. **Strict Tenant Isolation:** Every `pgvector` query enforces `WHERE tenant_id = $1 AND status = 'APPROVED'` backed by PostgreSQL Row-Level Security (RLS) so cross-tenant vector leakage is impossible.
5. **Memory Invalidation & Promotion:**
   * Marking a lesson `DEPRECATED` or `SUPERSEDED` immediately excludes it from retrieval (filtered by status join) and queues vector cleanup.
   * Any high-value advisory lesson can be **promoted** via an explicit human action into a `graph.spec_nodes` (`RULE`) node, turning a soft warning into a deterministic hard gate.
