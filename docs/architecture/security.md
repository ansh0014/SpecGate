# Security Architecture & Trust Boundaries

## 1. Non-Negotiable Security Rules

1. **Never Trust Raw Client Tenant Headers:** `X-Tenant-Id` from an external caller is **never** trusted for authorization or rate limiting. Tenant identity (`tenant_id`, `org_id`, `scopes`) is extracted **exclusively** from cryptographically verified Ed25519 JWTs or hashed API keys validated against `identity-tenant`.
2. **Never Trust Client-Submitted Diffs at Release Gates:** For authoritative CI / PR branch-protection checks, `repo-sync` / `verifier` fetches both the **trusted policy tree from `origin/main`** and the **exact diff from Git/GitHub**, never trusting an arbitrary diff string submitted by an AI agent.
3. **Never Treat `git worktree` or Standard App Containers as Security Sandboxes:** A `git worktree` isolates *files*, not OS privileges, networks, or secrets.

---

## 2. Authentication, Authorization & Transport Security

* **External Auth (`api-gateway` + `identity-tenant`):**
  * CLI & Web UI authenticate via short-lived **Ed25519 JWTs** (15m TTL) or scoped API keys (stored as Argon2id/SHA-256 hashes with prefix lookup).
  * `api-gateway` validates JWT signatures locally via cached JWKS keys, injects a signed internal `TenantContext` into gRPC metadata, and enforces per-tenant rate limits on the verified `tenant_id`.
* **Internal Service-to-Service mTLS:**
  * All internal gRPC channels use **mutual TLS (mTLS)** with short-lived X.509 certificates encoding service identity in the SAN (`spiffe://specgate.internal/sa/<service>`).
  * Sensitive RPCs (`audit.SignAttestation`, `identity.IssueToken`) enforce explicit caller-SAN allowlists.
* **GitHub Webhook Auth & Replay Protection (`webhook-ingress`):**
  * Constant-time `HMAC-SHA256` verification against `X-Hub-Signature-256` using the configured GitHub App webhook secret.
  * `X-GitHub-Delivery` UUID deduplication stored in `webhooks.deliveries` prevents replay attacks.
* **Secret Rotation:**
  * Dual-key overlap windows for JWT signing keys (JWKS `kid`), attestation Ed25519 keys (`keyId`), HMAC webhook secrets, and DB credentials so rotation occurs with zero downtime.

---

## 3. Data & Messaging Isolation

* **PostgreSQL Role Isolation & Row-Level Security (RLS):**
  * Each of the 11 cloud services uses a dedicated PostgreSQL role restricted to its own schema.
  * Multi-tenant tables (`contracts`, `scorecards`, `spec_nodes`, `spec_edges`, `memory_chunks`, `attestations`) enforce PostgreSQL **Row-Level Security (`CREATE POLICY tenant_isolation USING (tenant_id = current_setting('app.tenant_id')::uuid)`)**, set per transaction via `SET LOCAL app.tenant_id = ...` (compatible with PgBouncer transaction pooling!).
* **Kafka Security:** TLS encryption in transit + SASL/mTLS authentication + per-service **Kafka ACLs** restricting each service to only the exact topics it produces or consumes.
* **Repository Data Confidentiality:**
  * Raw source diffs are **never** persisted in long-term database tables or trace spans—only `diff_hash`, file paths, line numbers, and redacted violation messages are stored.
  * External embedding calls receive only human-approved lesson summaries (never raw source code or secrets), scrubbed by a secret-redaction filter prior to egress.

---

## 4. Policy Tamper Protection & Trusted Attestations

* **Tamper Protection:** When verifying a PR (`base_sha → head_sha`), `verifier` loads `.specgate/**` strictly from **`base_sha` (`origin/main`)**. If the PR diff modifies any file under `.specgate/**`, `verifier` sets `policyModified: true` and marks the check as requiring explicit human `CODEOWNERS` approval—preventing an AI agent from weakening its own rules in the same PR.
* **Signed Attestations (`audit-attestation`):** Ed25519 private signing keys live exclusively inside `audit-attestation` (never exposed to `verifier`, `api-gateway`, or agents). Attestations cryptographically bind `(repository, base_sha, head_sha, policy_tree_hash, policy_revision, contract_hash, diff_hash, verifier_version, verdict)`.

---

## 5. Isolated Execution Plane (For Untrusted Repository Tests / Scripts)

If SpecGate is configured to execute repository-supplied tests or build scripts (`go test`, `pytest`, custom scripts) remotely rather than static diff/AST analysis alone, execution **must never occur inside `verifier`**:
* **Separate Ephemeral Sandbox:** Runs inside a dedicated **Isolated Execution Plane** using microVMs (e.g., Firecracker / gVisor / hardened rootless sandbox), ephemeral per-run filesystems destroyed immediately after exit.
* **Strict Restrictions:**
  * **Zero network egress** (no internet, no access to internal gRPC/Kafka/PostgreSQL).
  * **Zero production secrets** mounted (no DB DSNs, no GitHub tokens, no signing keys).
  * **Strict cgroup limits:** Hard CPU, memory, PID, disk, and wall-clock execution timeouts (`e.g., 60s`).
  * Returns only structured exit code + bounded stdout/stderr summary (`evidence_hash`) back to `verifier`.
