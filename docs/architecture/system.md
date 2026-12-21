# System Boundaries, Ownership & Interface Matrices

## 1. Service Ownership & Boundary Matrix (All 12 Services)

Every service owns its logical PostgreSQL schema (no cross-service table writes; cross-service reads occur strictly via gRPC or Kafka domain events):

| # | Service | Lang | Owned Data (PG Schema / Store) | Public Interface | Internal gRPC Interface | Produced Events | Consumed Events | Scaling Axis |
|---|---|---|---|---|---|---|---|---|
| 1 | **`api-gateway`** | Go | None (stateless + JWKS cache) | HTTPS/HTTP3 `/api/v1/*` | gRPC Client only | None | None | External RPS |
| 2 | **`webhook-ingress`** | Go | `webhooks` (`deliveries`, `outbox_events`) | HTTPS `/webhooks/github` | None | `RepositoryUpdated`, `PullRequestOpened`, `PullRequestUpdated` | None | Webhook bursts |
| 3 | **`repo-sync`** | Go | `repos` (`repositories`, `sync_cursors`, `installations`) | None (GitHub API client) | `RepoSyncService` | `RepositoryConnected`, `SpecificationCreated/Updated`, `VerificationRequested` | `RepositoryUpdated`, `PullRequest*`, `VerificationCompleted` | Active repos & PR volume |
| 4 | **`verifier`** | Go | `verification` (`scorecards`, `outbox_events`) | None | `VerifierService` | `VerificationCompleted` | `VerificationRequested` | Diff/AST CPU bursts |
| 5 | **`spec-compiler`** | Python | `compiler` (`contracts`, `conflicts`, `outbox_events`) | None | `CompilerService` | `ContractCompiled`, `ContractInvalidated` | `Specification*`, `PolicyUpdated`, `PolicyException*`, `SpecGraphUpdated` | Compilation throughput |
| 6 | **`hybrid-memory`** | Python | `memory` (`lessons`, `memory_chunks`) | None | `MemoryService` | `EngineeringLessonCreated`, `EngineeringLessonApproved` | `MemoryIndexed` | Vector query QPS |
| 7 | **`spec-graph`** | Go | `graph` (`spec_nodes`, `spec_edges`, `exceptions`) | None | `SpecGraphService` | `SpecGraphUpdated`, `PolicyUpdated`, `PolicyException*` | `SpecificationSuperseded` | Graph traversal QPS |
| 8 | **`embedding-worker`** | Python | `memory.memory_chunks` (vector writer) | None (Embedding API client) | None | `MemoryIndexed` | `EngineeringLessonApproved`, `SpecificationUpdated`, `VerificationCompleted` | Embedding queue lag |
| 9 | **`outbox-cdc`** | Debezium / Go | Replication slot / outbox offsets | None | None | Publishes all outbox rows → Kafka | PostgreSQL WAL (`outbox_events`) | DB write throughput |
| 10 | **`audit-attestation`** | Go | `audit` (`attestations`, `audit_log`) | None | `AuditService` | None | `VerificationCompleted`, `PolicyUpdated`, `PolicyExceptionApproved` | Audit write throughput |
| 11 | **`identity-tenant`** | Go | `identity` (`orgs`, `tenants`, `api_keys`, `quotas`) | None (via Gateway) | `IdentityService` | None | `RepositoryConnected` | Auth/key management |
| 12 | **`specgate-cli`** | Go | Local SQLite (`.specgate/local.db`) | CLI + `stdio` MCP | None (calls Gateway HTTP/3) | None (syncs via Gateway) | None | Per developer / CI job |

---

## 2. Protobuf Package Organization (`proto/specgate/`)

All internal synchronous RPCs and Kafka event payloads are defined in versioned Protobuf v3 packages governed by `buf` breaking-change linting:

```text
proto/specgate/
├── common/v1/
│   ├── types.proto          # TenantContext, Sha256Hash, Revision, ErrorDetail
│   └── pagination.proto     # CursorRequest, CursorResponse
├── identity/v1/
│   └── identity.proto       # IssueToken, ValidateKey, GetQuota, GetJWKS
├── compiler/v1/
│   └── compiler.proto       # CompileContract, GetContract, ResolveConflict, InvalidateContract
├── graph/v1/
│   └── graph.proto          # ResolveEffectivePolicy, UpsertNode, UpsertEdge, ApproveException
├── memory/v1/
│   └── memory.proto         # SearchAdvisoryMemory, CreateLesson, ApproveLesson, DeprecateLesson
├── verifier/v1/
│   └── verifier.proto       # VerifyDiff, VerifyStream (large diffs/files), HealthCheck
├── audit/v1/
│   └── audit.proto          # SignAttestation, VerifyAttestation, ListAuditTrail
└── events/v1/
    ├── envelope.proto       # EventEnvelope (event_id, traceparent, tenant_id, repo_id, revision, payload)
    ├── repository.proto     # RepositoryConnected, RepositoryUpdated, PullRequestOpened/Updated
    ├── spec.proto           # SpecificationCreated/Updated/Superseded, PolicyUpdated, PolicyException*
    ├── contract.proto       # ContractCompiled, ContractInvalidated
    ├── verification.proto   # VerificationRequested, VerificationCompleted
    └── memory.proto         # EngineeringLessonCreated/Approved, MemoryIndexed, SpecGraphUpdated
```

---

## 3. API Communication Matrix (External → Internal)

| External Endpoint (`api-gateway`) | Auth Required | Downstream Call(s) | Pattern | SLA Target (Untested) |
|---|---|---|---|---|
| `POST /api/v1/contracts/compile` | Verified JWT / API Key | `spec-compiler.CompileContract` → `spec-graph` + `hybrid-memory` | Sync gRPC | p95 < 400ms |
| `GET /api/v1/contracts/{repo}/{ref}` | Verified JWT / API Key | `spec-compiler.GetContract` | Sync gRPC | p95 < 50ms |
| `POST /api/v1/verify` | Verified JWT / API Key | `verifier.VerifyDiff` (→ `audit-attestation.SignAttestation`) | Sync gRPC | p95 < 250ms (diff-only) |
| `POST /api/v1/graph/nodes` | Verified JWT (Admin/Maintainer) | `spec-graph.UpsertNode` | Sync gRPC | p95 < 80ms |
| `POST /api/v1/exceptions` | Verified JWT (Approver) | `spec-graph.ApproveException` | Sync gRPC | p95 < 80ms |
| `POST /api/v1/memory/search` | Verified JWT / API Key | `hybrid-memory.SearchAdvisoryMemory` | Sync gRPC | p95 < 200ms |
| `POST /api/v1/memory/lessons` | Verified JWT | `hybrid-memory.CreateLesson` | Sync gRPC | p95 < 100ms |
| `GET /api/v1/attestations/{sha}` | Verified JWT / API Key | `audit-attestation.VerifyAttestation` | Sync gRPC | p95 < 50ms |
| `POST /webhooks/github` (`webhook-ingress`) | GitHub `X-Hub-Signature-256` | PG Tx (`deliveries` + `outbox_events`) → `202 Accepted` | Async Outbox | p95 < 40ms |

---

## 4. Preventing Distributed Monolith Anti-Patterns

1. **Strict Schema Ownership:** Even when services share a PostgreSQL cluster initially, each service connects with its own DB role granted privileges **only** on its own schema (`verifier_role → verification.*`, `graph_role → graph.*`, etc.).
2. **Short Sync Chains:** Never exceed 2 synchronous gRPC hops. Any third-party network call (GitHub API, OpenAI/embedding API) is strictly forbidden on a synchronous user-facing verification hot path—it runs asynchronously via Kafka consumers.
3. **Graceful Degradation on Advisory Calls:** When `spec-compiler` calls `hybrid-memory` for advisory lessons, it enforces a strict **150ms deadline**; if `hybrid-memory` is slow or unavailable, compilation succeeds with `advisoryDegraded: true` rather than failing deterministic governance.
