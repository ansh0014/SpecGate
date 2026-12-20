# Problem Statement: Why AI Coding Agents Break Real Projects Over Time

## Executive Summary

AI coding agents (Cursor, Claude Code, Codex, Antigravity) write code 10× faster than humans, yet building a real multi-week project with them still breaks down in predictable ways.

The core problem is simple: **AI coding agents have short-term memory and no deterministic brakes.** Across multiple chats, branches, and weeks of work, they silently drift from your architecture, repeat bugs you already solved last month, and leave fake/stubbed code or out-of-scope edits that *you* only catch by reading hundreds of lines of diffs by eye.

---

## Four Daily-Life Failures

### 1. Contradicting & Stale Specs ("Which doc is actually true?")
In any real project, your decisions evolve over time across Markdown docs, ADRs, issues, and notes:
* In Week 1, `docs/architecture.md` says: *"Use gRPC between internal services."*
* In Week 3, a newer spec or issue says: *"Switch to REST and keep the gateway stateless."*

**The failure mode:** Both statements still sit in the repo. When you open a new AI chat in Week 4, the agent reads the older doc—or both with equal weight—and **guesses**, building the wrong thing before anyone warns you that the two docs contradict each other.

### 2. Probabilistic Prompt Rules With No Brakes ("The AI forgot mid-chat")
You give an agent clear rules at the start of a session:
* *"Only edit `services/auth/`."*
* *"Never import library X."*
* *"Do not leave `TODO`s, placeholder secrets, or 1-line stub files."*
* *"Add a unit test for every handler."*

**The failure mode:** Prompts are **probabilistic**. Halfway through a long session, the context window fills up, the agent forgets a constraint, modifies an unrelated folder, or leaves a stub behind—and then confidently reports *"All done!"* Asking an LLM to review its own diff ("homework grading itself") still misses violations.

### 3. Zero Long-Term Engineering Memory Across Chats ("Déjà vu bugs")
Every developer hits subtle, project-specific lessons that cost hours to debug—for example:
* *"Behind a reverse proxy, never rate-limit on `RemoteAddr`; always key on `X-Forwarded-For` or tenant ID."*
* *"Never mutate migration files after they are applied; add a new numbered migration."*

**The failure mode:** A fresh AI chat next month knows **nothing** about what burned you last month. Without persistent, structured engineering memory, both you and your AI agents repeat the exact same mistakes across sessions and repositories.

### 4. Manual Diff Review Becomes the Bottleneck
An AI agent can generate 15 files and 800 lines of code in 60 seconds. Because Git (`git push` / Pull Requests) has no awareness of your project's evolving specs or past postmortems, **you** become the human linter—manually scanning every import, config file, folder boundary, and test file before merging.

---

## Why Existing Tools Don't Solve This

| Tool Category | What It Does Well | Where It Falls Short |
|---|---|---|
| **Code Linters** (`golangci-lint`, `ruff`, `eslint`) | Syntax, formatting, and generic code style | Completely blind to *your* evolving project specs, ADRs, allowed folder scope, and past bug lessons |
| **Static Prompt Files** (`CLAUDE.md`, `.cursorrules`) | Gives AI agents static upfront hints | Just a prompt—cannot detect contradicting docs, gets forgotten in long chats, and cannot block a bad push or PR |
| **AI PR Reviewers** | High-level qualitative feedback | Probabilistic (LLM grading LLM), slow, costs tokens on every run, and still misses strict rule violations |
| **Raw MCP Wrappers** | Lets agents search docs/issues | Dumps raw, unranked, contradicting context into the chat with heavy token bloat |

---

## What Is Missing

Developers using AI coding agents need a **dedicated Agent Harness for Engineering Governance**—a structured control loop that:
1. Compiles scattered project specs into a single conflict-checked **Context Contract** before coding starts.
2. Recalls **long-term project memory** (past bugs, overrides, and architectural dependencies) automatically across sessions.
3. Isolates agent changes cleanly (e.g., via `git worktree`) so every task produces an exact, auditable diff.
4. Enforces **deterministic, zero-guesswork verification** before code is committed, pushed, or merged.
