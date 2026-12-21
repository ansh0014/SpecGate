# ADR-008: Strict Separation of Deterministic Policy vs. Advisory Semantic Memory

## Context
SpecGate combines explicit architectural rules/ADRs with semantic recall of past bugs, postmortems, and lessons via `pgvector`.

## Problem
Treating vector-similarity results as mandatory engineering rules causes unpredictable false-positive build failures, allows outdated or loosely similar text to override explicit ADRs, and destroys developer trust in the gate.

## Alternatives
1. **Unified RAG-driven enforcement:** Simple to prototype, but non-deterministic and prone to hallucinated or stale policy enforcement.
2. **Pure deterministic rules only:** Zero false positives from AI, but loses cross-session recall of unstructured bug lessons.
3. **Strict two-plane separation:** Deterministic Spec Graph + `.specgate/` rules control `PASS`/`FAIL`; `pgvector` memory is strictly **`[ADVISORY]`** until explicitly promoted by a human.

## Decision
Enforce a hard architectural boundary:
* **Deterministic Plane (`spec-graph`, `verifier`):** Approved rules, `SUPERSEDES` edges, `APPLIES_TO` globs, and active `expires_at` exceptions determine `PASS`/`FAIL`.
* **Advisory Plane (`hybrid-memory`, `embedding-worker`):** Only human-`APPROVED` lessons are indexed and returned in a separate `advisoryLessons[]` section, with a soft `150ms` timeout during compilation.

## Rationale
Preserves 100% deterministic release gating while still giving developers and AI agents valuable cross-session engineering recall.

## Trade-offs
Requires a lightweight human approval/promotion workflow to turn a recurring advisory lesson into an enforceable guardrail.

## Failure Implications
If `hybrid-memory` or the external embedding provider goes down, compilation degrades gracefully (`advisoryDegraded: true`) with zero impact on deterministic verification.

## Reconsideration Criteria
Never relax this boundary—semantic similarity must never autonomously create blocking policy.
