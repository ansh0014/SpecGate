# Idea: SpecGate — Context Compiler & Deterministic PR Gatekeeper

## Overview

**SpecGate** is an Atlassian Forge application that acts as the **pre-flight context compiler and post-flight deterministic PR gatekeeper** between Atlassian (Jira + Confluence) and AI coding harnesses (Claude Code, Cursor, Codex, Devin, and Rovo).

Aligned with the Codegeist 2026 theme—***"Build with context. Ship with confidence."***—SpecGate turns scattered, contradictory Atlassian records into a binding, token-lean **Context Contract** before a single line of code is written, and deterministically audits code diffs against that contract before a Jira ticket can close.

---

## Core Architecture: The 3-Step Closed Loop

### 1. Pre-Flight: Two-Stage Context Compiler & Drift Watcher (`jira:issuePanel` + Forge Triggers)
Inside any Jira ticket, an engineer clicks **Compile Context Contract** in the SpecGate Issue Panel (or lets `get_context_contract` auto-compile on first access):
* **Multi-Source Ingestion:** Fetches the ticket’s ADF description, comments, full **Changelog** (timestamps/author history), **Remote Links** (linked Confluence ADRs and runbooks), and **Issue Links** (blocking tickets and linked JSM incidents).
* **Two-Stage Compilation (Structured Extraction + Deterministic Resolution):**
  1. *Extraction & Human Sign-Off:* Parses structured ADF signals (headings, tables, callouts, `FORBID:`/`REQUIRE:` directives, code blocks, and protocol/package patterns) into candidate rules and lets the engineer review, resolve any conflicts, and freeze the contract with a cryptographic `contractHash`.
  2. *Deterministic Precedence:* Resolves direct rule overrides deterministically using the 4-tier authority and changelog/comment timestamp hierarchy (e.g., a newer Jira comment overriding an older Confluence ADR) and surfaces unresolved contradictions in the UI *before* coding starts.
* **Clear Contract Split (Guardrails vs. Acceptance Criteria):** Compiles a compact **Context Contract (JSON, <1,500 tokens)** stored in **Jira Entity Properties** with two distinct sections:
  * **Executable Guardrails (Hard Gate):** Machine-verifiable rules—forbidden imports/APIs, deprecated patterns, required test/migration paths, allowed directory boundaries, and config/security constraints.
  * **Behavioral Acceptance Criteria (Evidence-Tracked):** Functional requirements that agents map to changed files and test evidence (`ac_evidence`) for reviewer traceability.
* **Event-Driven Staleness Detection:** Forge product triggers (`avi:jira:updated:issue`, `avi:jira:commented:issue`) watch for mid-sprint edits or new comments. If requirements change after compilation, SpecGate automatically flips the contract to `STALE` or `CONFLICT_PENDING` and **invalidates any prior `PASS` scorecard** until re-verified.

### 2. In-Flight: Agent-Agnostic Control Plane (`rovo:mcp` + Thin `skill.md` Adapter)
Instead of exposing 39 noisy raw read/search tools, SpecGate exposes **3 high-signal MCP tools** via Forge’s `rovo:mcp` module (`asUser()` permission-scoped, with `app.rovo` metadata) paired with a lightweight, open-source **`skill.md`** client adapter that teaches external agents to call SpecGate instead of raw Jira/Confluence endpoints:
1. `get_context_contract(issueKey)` — Delivers the conflict-resolved, hash-stamped Context Contract in a single call (under 1,500 tokens), eliminating context bloat and truncation.
2. `verify_diff_against_contract(issueKey, diff, commitSha, prUrl?, acEvidence?)` — Deterministically audits the agent's unified diff against every executable guardrail, records AC traceability evidence, and binds the resulting scorecard to `commitSha`, `diffHash`, and `contractHash`.
3. `flag_context_conflict(issueKey, details)` — Allows an agent to report newly discovered spec ambiguities directly back onto the Jira issue, pausing release until resolved.

### 3. Post-Flight: Deterministic Go PR Gatekeeper (`jira:workflowValidator`)
When code is ready for review (via MCP agent submission, Go CLI, PR diff fetch, or direct diff paste inside the Jira Issue Panel):
* **Go Deterministic Verification Engine:** A stateless Go engine (runnable as a signed HTTP worker or local `specgate` CLI) parses unified diffs for hunk-aware added/removed-line checks—evaluating forbidden imports/APIs, regex/config/secret constraints, required file/test paths, and allowed directory blast radius—with full-file AST checks supported when full source files are supplied via the Go CLI/PR fetch. An in-process TypeScript fallback inside Forge ensures zero downtime if the external worker is offline.
* **Tamper-Evident Confidence Scorecard:** Writes a compact **Pass/Fail Confidence Scorecard** (bounded well under Jira's 32 KB Entity Property limit—never storing raw diffs) containing `verdict`, `commitSha`, `diffHash`, `contractHash`, AC evidence table, and line-level violation diagnostics.
* **Workflow Enforcement:** A Forge **`jira:workflowValidator`** checks the Entity Properties during status transitions and **blocks moving the ticket to `Done`** if the contract is `STALE`/`CONFLICT_PENDING`, if `scorecard.contractHash` doesn't match the current `contract.contractHash`, or if any critical guardrail failed.

---

## How SpecGate Is Fundamentally Different

SpecGate does **not** try to be another raw Jira MCP wrapper or another autonomous coding agent. It sits in the missing governance layer between them.

### 1. vs. Official Atlassian MCP & Open-Source Jira MCP Servers
* **What they do:** Pipe raw, unranked Jira JSON and Confluence markup into the LLM across 30+ granular tools. If a Jira comment contradicts an older Confluence ADR, both are returned with equal weight.
* **How SpecGate differs:** SpecGate **compiles, deduplicates, and conflict-resolves** Atlassian context upfront, flags human decisions when rules collide, and serves a single deterministic contract under 1,500 tokens.

### 2. vs. Software Factories & Autonomous Coding Agents (Devin, Rovo Dev, Coding Swarms)
* **What they do:** Focus on **repo-centric code execution**—spawning agents to write code, run unit tests, and open PRs. When they review their own output, an LLM grades code generated by an LLM (*probabilistic self-grading*). They are also locked to a single vendor runtime.
* **How SpecGate differs:**
  * **System-of-Record-Centric:** Models Jira as a state machine with Changelog history, JSM incident links, and workflow validators.
  * **Deterministic Verification:** Replaces "the AI says it looks good" with deterministic rule and diff checks tied to explicit contract constraints.
  * **Agent-Agnostic:** Governs Claude Code, Cursor, Codex, Devin, and Rovo simultaneously from one Atlassian source of truth.
  * **Hard Release Gate:** Enforces Definition of Done directly inside Jira via `jira:workflowValidator`, not just an advisory Git comment.

### 3. vs. Standalone `skill.md` Prompts & MCP Security Gateways
* **What a standalone `skill.md` does:** Instructs an agent on how to read raw Jira/Confluence tools and self-check its diff—but still suffers from 20k+ token bloat, probabilistic self-grading, no shared conflict-resolution UI in Jira, no mid-sprint staleness invalidation, and zero ability to block a Jira workflow transition.
* **What MCP security gateways do (TrueFoundry, Scalekit):** Operate at the network/transport layer—enforcing OAuth scoping, PII redaction, and rate limits.
* **How SpecGate differs:** Uses `skill.md` purely as a thin client adapter pointing agents to SpecGate's 3 Forge MCP tools, while owning the **compiled engineering contract, deterministic Go verification engine, drift invalidation, and hard Jira workflow gate**.

### Side-by-Side Comparison

| Dimension | Raw Jira/Confluence MCP | Software Factories (Devin / Rovo Dev) | SpecGate |
|---|---|---|---|
| **Primary Role** | Raw data transport | Autonomous code generation | Context compilation & PR governance |
| **Contradiction Handling** | None (dumps conflicting docs) | None (agent guesses) | Deterministic recency resolution + upfront conflict flags |
| **Token Footprint** | High (20–40 tool calls, 25k+ tokens) | High (repo + raw ticket dumps) | Minimal (1 MCP call, under 1,500 tokens) |
| **Verification Method** | None (one-way read pipe) | Probabilistic (LLM reviews LLM) | Deterministic diff & rule audit |
| **Agent Lock-In** | Client-agnostic | Single proprietary agent | **Agent-agnostic** (Claude Code, Cursor, Codex, Devin, Rovo) |
| **Jira Enforcement** | None | Posts links/comments | Hard **`jira:workflowValidator`** gate on `Done` |

---

## Codegeist 2026 Track Alignment

* **Primary Category — Apps for Software Teams:** Gives engineering teams conflict-resolved context upfront and deterministic PR confidence before shipping.
* **Bonus Track — Best App with Atlassian MCP:** Exposes high-signal governance tools via Forge `rovo:mcp` paired with an open-source `skill.md` for third-party coding harnesses.