# GitHub App Integration & Webhook Pipeline

## 1. GitHub App Capabilities

SpecGate integrates with GitHub exclusively via a **GitHub App** (never personal access tokens), providing:
* **Fine-grained, short-lived Installation Access Tokens** (1-hour TTL, scoped strictly to installed repositories).
* **Subscribed Webhook Events:** `installation`, `installation_repositories`, `push`, `pull_request` (`opened`, `synchronize`, `reopened`, `closed`), and `issues` (for issue-backed task specs).
* **GitHub Checks API (`checks:write`):** Publishes deterministic `SpecGate Verification` check runs with inline file/line annotations (`PASS` / `FAIL` / `STALE`) that enforce **Required Branch Protection Checks** on `main`.

---

## 2. Diagram #7 — GitHub Webhook Processing Sequence

```mermaid
sequenceDiagram
    participant GH as GitHub
    participant Proxy as Edge Proxy (TLS)
    participant WH as webhook-ingress (Go)
    participant PG as PostgreSQL (webhooks + outbox)
    participant CDC as outbox-cdc -> Kafka
    participant Sync as repo-sync (Go)
    participant Ver as verifier (Go)

    GH->>Proxy: POST /webhooks/github (X-Hub-Signature-256, X-GitHub-Delivery)
    Proxy->>WH: Forward HTTPS
    WH->>WH: Verify HMAC-SHA256 signature (<1ms)
    WH->>PG: BEGIN TX: INSERT deliveries(delivery_id) ON CONFLICT DO NOTHING
    alt Duplicate delivery_id
        PG-->>WH: 0 rows inserted
        WH-->>GH: 200 OK (Already Processed)
    else New Delivery
        WH->>PG: INSERT outbox_events (PullRequestUpdated, key=tenant:repo)
        PG-->>WH: COMMIT
        WH-->>GH: 202 Accepted (<40ms)
    end

    PG->>CDC: Stream outbox row -> specgate.repo.events.v1
    CDC->>Sync: Consume PullRequestUpdated (base_sha, head_sha)
    Sync->>GH: Fetch exact diff & trusted base .specgate/ via Installation Token
    Sync->>PG: TX: Update sync_cursor + INSERT outbox(VerificationRequested)
    PG->>CDC: Stream -> specgate.verification.events.v1
    CDC->>Ver: Consume VerificationRequested
    Ver->>Ver: Run deterministic diff/AST + policy tamper check
    Ver->>PG: TX: Save Scorecard + INSERT outbox(VerificationCompleted)
    PG->>CDC: Stream -> specgate.verification.events.v1
    CDC->>Sync: Consume VerificationCompleted
    Sync->>GH: POST /repos/{o}/{r}/check-runs (PASS/FAIL + line annotations)
```

---

## 3. Reliability, Ordering & Edge-Case Controls

1. **Fast Ingress (`<40ms` p95):** `webhook-ingress` **never** clones repos, calls GitHub APIs, compiles contracts, or generates embeddings inside the HTTP request handler. It strictly verifies the `X-Hub-Signature-256` HMAC, deduplicates on `X-GitHub-Delivery`, writes to `webhooks.deliveries` + `outbox_events` in one transaction, and returns `202 Accepted`.
2. **Duplicate Delivery Handling:** `webhooks.deliveries (delivery_id UUID PRIMARY KEY)` makes GitHub retries 100% idempotent.
3. **Out-of-Order Events & Exact Commit SHA Processing:**
   * A developer pushes commit `A`, then force-pushes commit `B` 2 seconds later; webhooks may arrive as `B` then `A`.
   * Every verification and Checks API update is bound to an **exact `(base_sha, head_sha)`**. `repo-sync` queries the PR's current `head.sha` and compares timestamps/commit ancestry before updating cursors, marking superseded commit checks as `skipped` / `stale` rather than overwriting `B`'s check with `A`'s result.
4. **Missing Webhooks & Reconciliation:**
   * GitHub does not guarantee 100% webhook delivery during outages. A periodic reconciliation sweep in `repo-sync` checks active repositories' default branch HEAD SHA and open PR HEAD SHAs against `repos.sync_cursors`, backfilling missed `push`/`pull_request` transitions.
5. **GitHub API Rate Limits & Large Repositories:**
   * Uses **conditional requests (`If-None-Match` / `ETag`)** which do not count against GitHub's primary rate limit on `304 Not Modified`.
   * Monitors `X-RateLimit-Remaining` and `X-RateLimit-Reset`; on low budget or `403`/`429`, `repo-sync` pauses its Kafka partition cleanly until reset.
   * For large repositories (millions of LOC), `repo-sync` **never performs full clones**: it fetches only the exact PR diff (`application/vnd.github.v3.diff`), the `.specgate/` tree at `base_sha` via Git Trees API, and individual changed `.go` blobs needed for AST checks.
6. **Repository Access Changes (`installation_repositories` removed):** Immediately revokes cached installation tokens, marks affected repositories `SUSPENDED` in `repos.repositories`, and stops background syncs.
