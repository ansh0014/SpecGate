# Distributed System Communication & Coordination Model

## 1. Communication Mode Selection Framework

Every operation in SpecGate is assigned to **one of five communication primitives** based on latency, consistency, fan-out, and failure requirements—never defaulting blindly to Kafka or gRPC:

1. **Direct Synchronous Unary gRPC:** Caller needs an immediate, authoritative answer (`<500ms`) with strong read-your-writes consistency.
2. **Client/Bidirectional Streaming gRPC:** Large payloads (multi-megabyte PR diffs + full `.go` AST files) that must avoid single-frame memory spikes.
3. **Durable Background Job (Single-Consumer Work Queue via Kafka Partitioned Group):** Long-running, failure-prone, or rate-limited external work (GitHub repo sync, embedding API calls) requiring backpressure and retries.
4. **Durable Domain Event (Kafka Multi-Consumer Fan-Out via Outbox/CDC):** A committed state transition that **2+ independent services** must react to asynchronously or replay historically.
5. **Scheduled Processing (Periodic Sweep):** Time-driven state transitions (expiring time-bounded `PolicyException` records, webhook reconciliation sweeps, outbox partition cleanup).

---

## 2. Operation-by-Operation Decision Matrix

| Operation | Mechanism | Justification |
|---|---|---|
| Local CLI / MCP `verify_diff` | Local Go engine + SQLite (or Sync gRPC to `verifier`) | Developer/agent needs immediate `PASS`/`FAIL` verdict; cannot wait on async queues. |
| Large PR diff + full-file AST verification | **Streaming gRPC** (`VerifierService.VerifyStream`) | Streams file chunks cleanly without exceeding 4 MiB default gRPC message caps or spiking gateway RAM. |
| Compile Context Contract (on-demand) | **Sync gRPC** (`api-gateway → spec-compiler → spec-graph`) | Agent/CLI blocks waiting for the `<1,500`-token contract before editing code. |
| Fetch Advisory Memory during compile | **Sync gRPC with soft 150ms deadline** (`spec-compiler → hybrid-memory`) | Fast `pgvector` HNSW lookup; degrades gracefully if unavailable. |
| Authoritative Policy / Exception check at Release Gate | **Sync gRPC** (`verifier` / `spec-graph` authoritative revision) | Eventual consistency is unacceptable on a merge gate; must verify latest DB revision. |
| GitHub Webhook ingestion (`push`, `pull_request`) | **Transactional Outbox → Kafka Domain Event** | Webhook must return `202 Accepted` within `<100ms`; GitHub retries aggressively on slow responses. |
| Incremental Git repo sync & spec extraction | **Kafka Durable Background Job** (`repo-sync`) | Subject to GitHub API rate limits and large repo clone/fetch latency; requires backpressure & retry. |
| Spec/Policy change → Contract invalidation | **Kafka Domain Event** (`SpecificationUpdated` / `PolicyUpdated`) | Multiple consumers react independently (`spec-compiler` invalidates cached contracts, `audit-attestation` logs change, `embedding-worker` re-indexes). |
| External Embedding generation & `pgvector` upsert | **Kafka Durable Background Job** (`embedding-worker`) | External embedding APIs have 200ms–2s latency, rate limits, and outages; must never block online RPCs. |
| GitHub Checks API status update after PR verification | **Kafka Domain Event** (`VerificationCompleted` → `repo-sync`) | Decouples deterministic verification from GitHub API availability/rate limits. |
| Expiring time-bounded Policy Exceptions | **Scheduled Sweep** (`spec-graph` every 60s) + **Read-Time Guard** (`expires_at > NOW()`) | Read-time check guarantees zero-lag enforcement even if the sweeper is delayed; sweeper emits `PolicyExceptionExpired` for audit & contract invalidation. |
| Missing GitHub webhook reconciliation | **Scheduled Sweep** (`repo-sync` periodic HEAD SHA check) | Recovers silently dropped webhook deliveries by comparing remote branch HEADs against `sync_cursors`. |

---

## 3. Backpressure & Flow Control

* **Edge Ingress (`api-gateway`):** Per-tenant token-bucket rate limits (keyed on verified JWT `tenant_id`, never raw headers) + request body caps (`5 MiB` unary, streaming for larger payloads). Returns `429 Too Many Requests` with `Retry-After`.
* **Internal gRPC:** Bounded `MaxConcurrentStreams` per server replica, mandatory caller-supplied deadlines (`context.WithTimeout`), and immediate cancellation propagation so timed-out clients stop downstream CPU/DB work.
* **Kafka Consumers (`repo-sync`, `embedding-worker`):** Explicit `max.poll.records` and bounded worker semaphores. When external APIs (GitHub or Embedding Provider) return `429`, consumers pause partition consumption (`pause()`/`resume()`) with exponential backoff instead of crashing or dropping offsets.
* **Database Protection:** PgBouncer transaction pooling caps active PostgreSQL backend connections per service role so traffic spikes queue safely rather than exhausting DB memory.

---

## 4. Multi-Agent Coordination Without a Centralized Coding Harness

When 3 independent AI agents (e.g., Cursor, Claude Code, Codex) edit the same repository simultaneously:
1. **Isolated Worktrees & Scopes:** Each agent runs in its own `git worktree` and branch with a scoped `ALLOWED_DIRS` guardrail in its Context Contract.
2. **Shared Authoritative Policy Revision:** All agents receive contracts stamped with the repository's current `policy_revision` and `policy_tree_hash`.
3. **Serialized Merge-Time Verification:** On PR open/update, `verifier` evaluates each PR against the **current `origin/main` policy tree** and latest `policy_revision`. If Agent A merges a spec change, `ContractInvalidated` fires and Agent B's stale `PASS` scorecard is rejected at the merge gate until re-verified against the new `main`.
