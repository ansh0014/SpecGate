# Idea: SpecGate — An Agent Harness for Engineering Specs & Deterministic Verification

## Vision

Inspired by local-first, structured agent harnesses (such as LearnHarness's closed-loop model for learning), **SpecGate** is an open-source **Agent Harness for building and shipping software with AI coding agents**.

Instead of relying on long prompts, static `.cursorrules` files, or an LLM grading its own homework, SpecGate wraps your everyday coding workflow in a tight, repeatable **4-stage control loop**—so you focus on building features while SpecGate manages your specs, long-term engineering memory, worktree isolation, and deterministic diff verification.

---

## The 4-Stage SpecGate Loop

### 1. Compile & Resolve (`Specs → Context Contract`)
Before an agent edits a single file, SpecGate ingests your task's sources (repo Markdown specs, ADRs, issues, and explicit overrides):
* **Conflict Detection:** Detects when two documents contradict each other (e.g., an older ADR vs. a newer task spec) and surfaces the conflict upfront for a human decision instead of letting the agent guess.
* **Two-Part Context Contract:** Produces a compact, hash-stamped contract split cleanly into:
  * **Executable Guardrails (Hard Gate):** Machine-verifiable rules—forbidden imports/libraries, forbidden patterns/placeholders, config/secret rules, required file/test paths, and allowed directory boundaries.
  * **Behavioral Acceptance Criteria (Traceability):** Functional goals mapped to changed files and test evidence.

### 2. Remember & Recall (`Hybrid Spec Graph + Long-Term Memory`)
SpecGate maintains persistent, cross-session engineering memory that grows smarter the longer you use it:
* **Explicit Spec Graph:** Tracks exact relationships (`SUPERSEDES`, `APPLIES_TO`, `BLOCKS`, `DEPENDS_ON`) so overrides and module-specific rules resolve deterministically.
* **Semantic Memory Recall:** Recalls relevant past bug postmortems and architectural lessons automatically whenever you start a new task touching a similar area—stopping déjà vu bugs before they happen.

### 3. Isolate & Constrain (`git worktree` + Thin Agent Interface)
* **Worktree Isolation:** Each agent task runs in its own isolated `git worktree` and feature branch—preventing file collisions across parallel agents, guaranteeing a clean `git diff main...HEAD`, and allowing instant zero-risk rollback if a run goes off the rails.
* **Token-Lean Agent Surface:** Hands the agent only the resolved Context Contract + recalled memory (3 high-signal actions: get contract, verify diff, flag conflict) instead of dumping 20 raw docs into the chat.

### 4. Verify & Gate (`Deterministic Confidence Scorecard`)
When the agent finishes coding, SpecGate deterministically audits the diff against every executable guardrail:
* **Line-Level Confidence Scorecard:** Outputs `PASS` or `FAIL` with exact `file:line` violations, bound to the commit SHA, diff hash, and contract hash.
* **Drift Protection:** If a spec changes mid-task, prior `PASS` scorecards are automatically invalidated until re-verified against the updated contract.
* **Hard Release Gate:** Blocks merging/pushing (via local CLI / `git pre-push` hook / CI PR gate, plus optional external tracker integrations) whenever `CRITICAL` guardrails fail.

---

## Concrete Daily-Life Use Cases

### Use Case 1: Solo Dev + AI Coding Agents (Daily Guardrails)
* **Situation:** You are building a multi-folder project over several weeks with Cursor / Claude Code. Your repo has rules like *"no hardcoded secrets"*, *"no `TODO`/placeholder stubs"*, *"only edit `services/auth/` for this task"*, and *"every handler needs a test."*
* **With SpecGate:** You start the task in an isolated `git worktree`, the agent reads the compiled contract, and before you commit or push, SpecGate audits the diff in milliseconds and catches any violation with exact `file:line` diagnostics.

### Use Case 2: Stopping Repeat Bugs Across Chats (Long-Term Memory)
* **Situation:** Last month you spent hours fixing a subtle reverse-proxy rate-limiting bug. Today you open a fresh AI chat to build a new service.
* **With SpecGate:** You saved that lesson once (`remember`). When you compile a contract for the new service, SpecGate automatically recalls that exact postmortem and attaches it as a guardrail/warning so neither you nor the agent repeats the mistake.

### Use Case 3: Clean PR Gate & Visual Dashboard
* **Situation:** You (or a contributor) open a Pull Request, or you want to inspect all active contracts, conflicts, scorecards, and stored lessons in one place.
* **With SpecGate:** CI runs the deterministic verifier on the PR diff to block bad merges, while your personal Web Dashboard lets you inspect contracts, resolve conflicts, test diffs in a live playground, and search your long-term engineering memory.

---

## How SpecGate Differs From Existing Tools

| Dimension | Static Prompt (`CLAUDE.md`) | Code Linters | AI PR Reviewers | **SpecGate** |
|---|---|---|---|---|
| **Contradiction Detection** | None | None | Probabilistic | **Upfront conflict detection & override resolution** |
| **Long-Term Memory** | Manual edits only | None | None | **Hybrid Spec Graph + semantic postmortem recall** |
| **Agent Isolation** | None | None | None | **`git worktree` per-task isolation & clean diffs** |
| **Verification** | Agent self-checks | Syntax/style only | LLM grades LLM | **Deterministic guardrail & diff audit** |
| **Enforcement** | Advisory prompt | Style checks | PR comment | **Hard pre-push / CI / workflow gate** |

---

## Project Plan (High-Level Phases)

> **Note:** Technical stack, storage, and deployment details will be discussed and finalized separately in [system.md](file:///d:/Project-l/SpecGate/docs/system.md) before locking implementation.

1. **Phase 1 — Product & Architecture Alignment:** Finalize problem statement, core 4-stage harness workflow, and discuss/lock technical design in `docs/system.md`.
2. **Phase 2 — Core Harness Loop (Compile + Verify + Worktree CLI):** End-to-end local loop from repo specs → Context Contract → isolated `git worktree` → deterministic `PASS`/`FAIL` scorecard.
3. **Phase 3 — Hybrid Long-Term Memory (Spec Graph + Semantic Recall):** Persist lessons, ADRs, and override edges so future contracts automatically recall relevant constraints.
4. **Phase 4 — Agent Integration & Visual Dashboard:** Connect coding agents cleanly (local MCP / thin skill adapter) and build the personal Web Dashboard (`frontend/`) for contracts, conflicts, diff playground, and memory search.
5. **Phase 5 — Automated Gates & Deployment:** Add `git pre-push` / GitHub Action PR gating and production deployment packaging.
