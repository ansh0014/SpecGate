# ADR-001: Dual-Tier Local-First Architecture (Go CLI + SQLite + Cloud Control Plane)

## Context
Developers run AI coding agents locally (`git pre-push`, `git worktree`, local MCP) while organizations also need centralized multi-repo governance, hybrid memory, and GitHub PR verification.

## Problem
A cloud-only governance system blocks developers when offline or adds network latency to every local diff check, whereas a local-only CLI cannot provide shared multi-repo memory, GitHub webhook orchestration, or centralized audit attestations.

## Alternatives
1. **Cloud-only platform:** High friction for local dev; fails completely offline.
2. **Local-only CLI:** Zero multi-repo sync, no GitHub App Checks automation, no centralized audit trail.
3. **Dual-Tier (Local Go binary + embedded SQLite WAL/FTS5 + Cloud Control Plane):** Local offline fast path paired with authoritative cloud sync.

## Decision
Adopt the **Dual-Tier Local-First Architecture**: `specgate-cli` embeds SQLite (WAL + FTS5) at `.specgate/local.db` for `<20ms` offline verification and local `stdio` MCP, syncing contracts/lessons/scorecards with Tier 2 when online.

## Rationale
Eliminates developer friction on the inner loop while preserving centralized multi-tenant governance and authoritative CI checks.

## Trade-offs
Requires cache freshness tracking (`policy_revision`, `synced_at`) and explicit `OFFLINE_CACHED` labeling so stale local caches never masquerade as authoritative merge approvals.

## Failure Implications
If Tier 2 is unreachable, local developers continue verifying against cached rules and queuing scorecards in `offline_sync_queue`; remote CI gates remain fail-closed until Tier 2 recovers.

## Reconsideration Criteria
Reconsider embedded SQLite only if local repos require multi-process concurrent write throughput exceeding SQLite WAL limits (unlikely on a single workstation).
