# Idea: SpecGate — Spec, Memory & Deterministic Verification Layer for AI Coding Harnesses

## Vision

**SpecGate** is **not** another AI coding harness—**Cursor, Claude Code, Codex, and Antigravity are already your coding harnesses.**

Instead, SpecGate is the open-source **Spec Compiler, Long-Term Engineering Memory, and Deterministic Verification Sidecar** that sits *beside* **any** AI coding harness. You keep using the coding agents you already love, while SpecGate compiles your repo's specs, remembers past engineering lessons across chats, isolates task diffs cleanly, and enforces hard deterministic guardrails before code is committed, pushed, or merged.

---

## The 4-Stage Control Loop

### 1. Compile & Resolve (`Repo Specs → Context Contract`)
Before an agent edits a single file, SpecGate ingests your project's spec sources (repo Markdown ADRs, task specs, GitHub issues/PR notes, and explicit overrides):
* **Conflict Detection:** Detects when two documents contradict each other (e.g., an older ADR vs. a newer task spec) and surfaces the conflict upfront for a human decision instead of letting the agent guess.
* **Two-Part Context Contract:** Produces a compact (`<1,500` tokens), SHA-256 hash-stamped contract split cleanly into:
  * **Executable Guardrails (Hard Gate):** Machine-verifiable rules—forbidden imports/libraries, forbidden patterns/placeholders, config/secret rules, required file/test paths, and allowed directory boundaries.
  * **Behavioral Acceptance Criteria (Traceability):** Functional goals mapped to changed files and test evidence.

### 2. Remember & Recall (`Hybrid Spec Graph + Semantic Memory`)
SpecGate maintains persistent, cross-session engineering memory that grows smarter every week:
* **Explicit Spec Graph:** Tracks exact relationships (`SUPERSEDES`, `APPLIES_TO`, `BLOCKS`, `DEPENDS_ON`) so overrides and module-specific rules resolve deterministically.
* **Semantic Memory Recall (`pgvector`):** Recalls relevant past bug postmortems and architectural lessons automatically whenever you start a new task touching a similar area—stopping déjà vu bugs before they happen.

### 3. Constrain & Isolate (`Local MCP + Optional git worktree`)
* **Token-Lean MCP Surface:** Exposes 3 high-signal tools (`get_context_contract`, `verify_diff_against_contract`, `flag_context_conflict`) directly to Cursor, Claude Code, Codex, and Antigravity—no Jira/Atlassian lock-in, no dumping 20 raw docs into the chat.
* **Optional `git worktree` Isolation:** Running each agent task in its own `git worktree` branch prevents file collisions across parallel agents, guarantees a clean `git diff main...HEAD`, and allows instant zero-risk rollback.

### 4. Verify & Gate (`Deterministic Confidence Scorecard`)
When the agent finishes coding, SpecGate deterministically audits the diff against every executable guardrail:
* **Line-Level Confidence Scorecard:** Outputs `PASS` or `FAIL` with exact `file:line` violations, bound to `commitSha`, `diffHash`, and `contractHash`.
* **Drift Protection:** If a spec changes mid-task, prior `PASS` scorecards are automatically invalidated until re-verified against the updated contract.
* **Hard Release Gate:** Blocks bad commits/merges via local **Go CLI / `git pre-push` hook** and **GitHub Actions PR checks** whenever `CRITICAL` guardrails fail.

---

## Concrete Daily-Life Use Cases

### Use Case 1: Solo Dev + AI Coding Agents (Daily Guardrails)
* **Situation:** You are building a multi-folder project over several weeks with Cursor / Claude Code. Your repo has rules like *"no hardcoded secrets"*, *"no `TODO`/placeholder stubs"*, *"only edit `services/auth/` for this task"*, and *"every handler needs a test."*
* **With SpecGate:** The agent fetches the compiled contract via local MCP before coding, and before you commit or push, the Go verifier audits `git diff` in milliseconds and catches any violation with exact `file:line` diagnostics.

### Use Case 2: Stopping Repeat Bugs Across Chats (Long-Term Memory)
* **Situation:** Last month you spent hours fixing a subtle reverse-proxy rate-limiting bug (*"never rate-limit on `RemoteAddr` behind Traefik"*). Today you open a fresh AI chat to build a new service.
* **With SpecGate:** You saved that lesson once. When you compile a contract for the new service, SpecGate automatically recalls that exact postmortem from memory and attaches it as a guardrail/warning so neither you nor the agent repeats the mistake.

### Use Case 3: GitHub PR Gate & Personal Web Dashboard (`frontend/`)
* **Situation:** You (or a contributor) open a Pull Request, or you want to inspect all active contracts, conflicts, scorecards, and stored lessons in one place.
* **With SpecGate:** A GitHub Action runs the Go CLI verifier on `git diff origin/main...HEAD` to block bad merges, while your Web Dashboard (`frontend/`) lets you manage contracts, resolve conflicts, test diffs in a live playground, and search your Spec Graph + `pgvector` memory.

---

## How SpecGate Differs From Existing Tools

| Dimension | Static Prompt (`CLAUDE.md`) | Code Linters | AI PR Reviewers | AI Coding Harnesses (Cursor / Claude Code) | **SpecGate (Sidecar)** |
|---|---|---|---|---|---|
| **Primary Role** | Static text hints | Syntax/style checks | LLM code review | Runs LLM coding loop | **Spec compiler, memory & deterministic gate** |
| **Contradiction Detection** | None | None | Probabilistic | Guesses when docs conflict | **Upfront conflict detection & override resolution** |
| **Long-Term Memory** | Manual edits only | None | None | Resets per chat | **Hybrid Spec Graph + `pgvector` recall** |
| **Verification** | Agent self-checks | Syntax/style only | LLM grades LLM | Probabilistic | **Deterministic Go diff & AST audit** |
| **Enforcement** | Advisory prompt | Style checks | PR comment | None | **Hard `pre-push` & GitHub PR gate** |
