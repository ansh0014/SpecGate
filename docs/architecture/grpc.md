# Internal gRPC Architecture & Protobuf Contracts

## 1. Core gRPC Service Contracts

All internal synchronous APIs use **Protobuf v3** over **gRPC HTTP/2** with mandatory `TenantContext` propagation (derived strictly from verified JWTs at `api-gateway`, never untrusted client headers):

```protobuf
syntax = "proto3";
package specgate.verifier.v1;

import "specgate/common/v1/types.proto";

service VerifierService {
  // Unary RPC for typical diffs (< 4 MiB)
  rpc VerifyDiff(VerifyDiffRequest) returns (VerifyDiffResponse);

  // Client-streaming RPC for large PR diffs + full source files for AST analysis
  rpc VerifyStream(stream VerifyStreamChunk) returns (VerifyDiffResponse);
}

message VerifyDiffRequest {
  specgate.common.v1.TenantContext tenant = 1;
  string repository_id = 2;
  string base_sha = 3;
  string head_sha = 4;
  string policy_tree_hash = 5;
  uint64 expected_policy_revision = 6;
  bytes unified_diff = 7;
  repeated SourceFile ast_files = 8;
}
```

### Unary vs. Streaming RPC Justification
* **Unary RPCs (Default):** `CompileContract`, `ResolveEffectivePolicy`, `SearchAdvisoryMemory`, `SignAttestation`, `IssueToken`, and `VerifyDiff` (payloads `< 4 MiB`). Simple to trace, retry, and deadline-bound.
* **Client-Streaming RPC (`VerifierService.VerifyStream`):** Large monorepo PRs with full `.go` source files for AST inspection can exceed `4 MiB`. Streaming chunks (metadata frame → diff frames → source file frames) prevents memory spikes at `api-gateway` and enforces strict streaming byte quotas.

---

## 2. Deadlines, Cancellation & Bounded Retries

| RPC | Caller Deadline | Retryable? | Retry Policy |
|---|---|---|---|
| `identity.GetJWKS` | `2s` | Yes (idempotent) | 3 attempts, 50ms→200ms jitter on `UNAVAILABLE` |
| `spec-graph.ResolveEffectivePolicy` | `300ms` | Yes (read-only) | 2 attempts, 30ms jitter on `UNAVAILABLE` |
| `hybrid-memory.SearchAdvisoryMemory` | `150ms` (soft) | No (degrade fast) | 0 retries; compiler continues with `advisoryDegraded=true` |
| `spec-compiler.CompileContract` | `3s` | Yes (idempotent by input hash) | 2 attempts on `UNAVAILABLE` |
| `verifier.VerifyDiff` | `5s` | Yes (deterministic & idempotent) | 2 attempts on `UNAVAILABLE` |
| `audit.SignAttestation` | `2s` | Yes (idempotent by `idempotency_key`) | 3 attempts on `UNAVAILABLE` |
| Mutating writes without idempotency key | `3s` | **Never** | Client must supply `idempotency_key` before retrying |

* **Deadline Propagation:** `api-gateway` sets a top-level request context deadline; every downstream gRPC call inherits the remaining budget automatically via HTTP/2 `grpc-timeout` header.
* **Cancellation Propagation:** If an external client disconnects, `api-gateway` cancels its Go `context.Context`, sending HTTP/2 `RST_STREAM` downstream so `verifier` or `spec-compiler` immediately aborts CPU/SQL work.

---

## 3. Connection Management, Health Checks & Backpressure

* **Keepalive & Connection Recycling:**
  * Client keepalive: `Time: 30s`, `Timeout: 10s`, `PermitWithoutStream: false`.
  * Server `MaxConnectionAge: 5m` (+ random 0–30s jitter), `MaxConnectionAgeGrace: 30s`.
* **Standard Health Checking:** Every gRPC server implements the official **`grpc.health.v1.Health`** protocol (`SERVING` / `NOT_SERVING`), reporting `NOT_SERVING` during graceful shutdown (`SIGTERM` drain) or when its owned PostgreSQL pool is unreachable.
* **Backpressure:** Every server sets `MaxConcurrentStreams` (e.g., `256` for Go services, `64` for Python `grpcio` async servers) and returns `RESOURCE_EXHAUSTED` when internal worker semaphores are saturated, rather than allowing unbounded goroutine/memory growth.

---

## 4. Security, mTLS & Trace Propagation

* **Mutual TLS (mTLS):** Internal gRPC channels authenticate both client and server using short-lived X.509 certificates signed by an internal CA, encoding the service identity in the certificate SAN (e.g., `spiffe://specgate.internal/ns/core/sa/api-gateway`).
* **Service Authorization:** Sensitive RPCs (e.g., `audit.SignAttestation`, `identity.IssueToken`) verify the caller's mTLS SAN in a gRPC interceptor—preventing compromised lower-trust services from forging attestations.
* **Error Mapping:** All internal errors use canonical gRPC status codes (`INVALID_ARGUMENT`, `FAILED_PRECONDITION` for stale revisions, `ALREADY_EXISTS`, `PERMISSION_DENIED`, `RESOURCE_EXHAUSTED`, `UNAVAILABLE`) with structured `specgate.common.v1.ErrorDetail` trailers so `api-gateway` maps them deterministically to HTTP status codes.
* **OpenTelemetry Propagation:** `otelgrpc` interceptors automatically inject/extract W3C `traceparent` and `tracestate` via gRPC HTTP/2 metadata headers on every unary and streaming call.
