# System Architecture: SpecGate

## 1. Architectural Overview

SpecGate uses a decoupled two-plane architecture that separates **Atlassian governance, drift detection, and state management** from **deterministic code verification**:

1. **Control Plane (Atlassian Forge — Node.js/TypeScript):** Runs natively inside Atlassian Cloud. Handles authentication (`asUser()`), Jira and Confluence REST API ingestion, two-stage ADF extraction and changelog-based conflict resolution, event-driven staleness triggers (`avi:jira:updated:issue`, `avi:jira:commented:issue`), Jira Entity Property persistence, the `rovo:mcp` server interface, and the `jira:workflowValidator` transition gate.
2. **Verification Plane (Go Rule & Diff Engine + Local CLI + Forge Fallback):** A stateless, deterministic Go verification engine (`pkg/verifier`) exposed both as an HMAC-signed HTTP verification service and an optional standalone `specgate` CLI. It performs hunk-aware unified diff analysis (imports, APIs, regex/config/secret rules, required file/test paths, directory blast-radius boundaries) and supports full-file AST checks when full file contents are supplied via the Go CLI or PR fetch. If external Go worker egress is unavailable during judging, SpecGate falls back automatically to an in-process TypeScript evaluator inside Forge sharing the exact same contract JSON schema.

### Core Design Principles

* **Jira Operational State + PostgreSQL Audit and Memory:** The current Context Contract, conflict flags, and Confidence Scorecard are stored on the Jira issue via **Jira Entity Properties** (strictly bounded under Jira's 32 KB per-property limit; raw diffs are never persisted) so the workflow validator can read them. PostgreSQL stores audit records and `pgvector` long-term memory, scoped by tenant.
* **Two-Stage Compilation (Structured Extraction + Deterministic Resolution):** Candidate rules are extracted from structured ADF blocks, explicit directives (`FORBID:`, `REQUIRE:`), and domain/protocol patterns with human review/freeze in the Issue Panel; once structured, rule precedence (4-tier authority + Changelog timestamps) and diff verification are 100% deterministic.
* **Cryptographic Freshness & Anti-Spoofing:** Every Context Contract carries a SHA-256 `contractHash`, and every Confidence Scorecard binds `contractHash`, `diffHash`, `commitSha`, and optional `prUrl`. Mid-sprint ticket edits automatically mark contracts `STALE` and invalidate old `PASS` scorecards.
* **Token-Lean MCP Surface:** Exposes 3 high-signal MCP tools via `rovo:mcp` rather than 30+ raw read endpoints, keeping every Context Contract payload under 1,500 tokens.

---

## 2. High-Level Design (HLD)

```mermaid
flowchart TB
    subgraph AtlassianCloud [Atlassian Cloud Tenant]
        JiraIssue[Jira Issue - ADF, Comments, Changelog]
        Confluence[Confluence - Linked ADRs and Runbooks]
        JSM[Jira Service Management - Linked Incidents]
        WorkflowEngine[Jira Workflow Engine]
        EntityProps[(Jira Entity Properties)]
    end

    subgraph ForgeControlPlane [SpecGate Forge App - Control Plane]
        IssuePanel[jira:issuePanel - UI Kit]
        Compiler[Two-Stage Context Compiler]
        DriftTrigger[Forge Product Triggers - Drift Watcher]
        MCPServer[rovo:mcp Server - 3 Actions]
        Validator[jira:workflowValidator]
        FallbackEval[In-Process TS Fallback Evaluator]
    end

    subgraph VerificationPlane [Go Deterministic Verification Plane]
        GoEngine[Go Diff & Rule HTTP Service]
        GoCLI[Optional Go specgate CLI - Full-File AST]
    end

    subgraph ExternalHarnesses [AI Coding Harnesses]
        ClaudeCode[Claude Code]
        Cursor[Cursor / Codex]
        Devin[Devin / Rovo Studio]
    end

    IssuePanel -->|Trigger Compile / Approve| Compiler
    JiraIssue -->|Issue Updated / Commented| DriftTrigger
    DriftTrigger -->|Mark STALE & Invalidate PASS| EntityProps
    Compiler -->|Read ADF, Links, Changelog| JiraIssue
    Compiler -->|Fetch Remote Links| Confluence
    Compiler -->|Fetch Linked Bugs/Incidents| JSM
    Compiler -->|Persist Contract JSON + contractHash| EntityProps

    ClaudeCode -->|OAuth 2.1 + skill.md| MCPServer
    Cursor -->|OAuth 2.1 + skill.md| MCPServer
    Devin -->|Native Rovo / MCP| MCPServer
    GoCLI -.->|Local Full-File AST Audit| GoEngine

    MCPServer -->|get_context_contract| EntityProps
    MCPServer -->|verify_diff_against_contract| GoEngine
    IssuePanel -->|Manual, PR URL, or Sample Diff Audit| GoEngine
    GoEngine -.->|Fallback if Offline| FallbackEval
    GoEngine -->|Write Scorecard - commitSha + contractHash| EntityProps

    WorkflowEngine -->|On Transition to Done| Validator
    Validator -->|Verify PASS + contractHash Match| EntityProps
    Validator -->|Allow or Block Transition| WorkflowEngine
```

### Component Responsibilities

| Component | Runtime | Responsibility |
|---|---|---|
| `jira:issuePanel` | Forge UI Kit | Renders contract compilation status (`READY`/`STALE`/`CONFLICT_PENDING`), human conflict resolution UI, AC traceability table, manual/PR/sample diff input, and the Confidence Scorecard. |
| **Two-Stage Context Compiler** | Forge Node.js | Extracts structured guardrails & behavioral ACs from Jira ADF, Changelog, Confluence Remote Links, and JSM Links; resolves overrides by 4-tier authority/recency; stamps `contractHash`. |
| **Drift Watcher Triggers** | Forge Triggers | Listens to `avi:jira:updated:issue` and `avi:jira:commented:issue`; recalculates source fingerprint and marks contracts `STALE` / invalidates prior `PASS` scorecards on mid-sprint spec changes. |
| `rovo:mcp` Server | Forge Runtime | Exposes `get_context_contract`, `verify_diff_against_contract`, and `flag_context_conflict` (`asUser()`, OAuth 2.1, `app.rovo` metadata) to external agents and Rovo. |
| **Go Verification Engine** | Go HTTP + CLI | Parses unified diffs for hunk-aware added/removed-line checks (forbidden imports/APIs, regex/config rules, required test/file paths, directory boundaries); supports full-file AST checks via the shared Go CLI/PR fetch. |
| `jira:workflowValidator` | Forge Lambda | Blocks Jira transitions (such as `In Review` to `Done`) when the contract is `STALE`/`CONFLICT_PENDING`, the scorecard is missing/failed, or `scorecard.contractHash != contract.contractHash`. |

---

## 3. Low-Level Design (LLD)

```mermaid
sequenceDiagram
    actor Engineer
    participant Panel as jira:issuePanel
    participant Compiler as ContextCompiler
    participant AtlassianAPI as Jira and Confluence APIs
    participant Props as Jira Entity Properties
    actor Agent as Coding Agent
    participant MCP as rovo:mcp Server
    participant Go as Go Rule Engine
    participant JiraWF as Jira Workflow Engine
    participant Gate as jira:workflowValidator

    Note over Engineer,Props: Phase 1 - Pre-Flight Context Compilation
    Engineer->>Panel: Click Compile Context Contract
    Panel->>Compiler: invoke compileContract(issueKey)
    Compiler->>AtlassianAPI: GET /rest/api/3/issue/{key}?expand=changelog and /remotelink
    AtlassianAPI-->>Compiler: Issue ADF, Comments, Changelog, Issue Links
    Compiler->>AtlassianAPI: GET /wiki/api/v2/pages/{pageId}?body-format=atlas_doc_format
    AtlassianAPI-->>Compiler: Linked Confluence ADR / Runbook ADF
    Compiler->>Compiler: Parse ADF, Sort by Authority/Timestamp, Detect Conflicts
    alt Unresolved Contradiction Found
        Compiler->>Props: PUT specgate.contract (status = CONFLICT_PENDING)
        Compiler-->>Panel: Render Conflict Alert for Human Resolution
    else Clean or Auto-Resolved
        Compiler->>Props: PUT specgate.contract (status = READY, max 1500 tokens)
        Compiler-->>Panel: Render Compiled Context Contract
    end

    Note over Agent,Props: Phase 2 - In-Flight Agent Execution, Drift Check, and Diff Audit
    Agent->>MCP: get_context_contract(issueKey)
    MCP->>Props: GET specgate.contract (auto-compile if missing)
    Props-->>MCP: Context Contract JSON (contractHash, Guardrails, ACs)
    MCP-->>Agent: Return Executable Guardrails & Behavioral ACs (<1500 tokens)

    Agent->>Agent: Implement Feature and Generate Unified Git Diff + commitSha

    Agent->>MCP: verify_diff_against_contract(issueKey, unifiedDiff, commitSha, acEvidence)
    MCP->>Props: GET specgate.contract
    MCP->>Go: POST /v1/verify (HMAC-Signed Contract + Diff, FallbackEval on timeout)
    Go->>Go: Parse Diff Hunks and Evaluate Path, Import, Config, Boundary, and Pattern Rules
    Go-->>MCP: Confidence Scorecard (PASS/FAIL + Line Violations + diffHash)
    MCP->>Props: PUT specgate.scorecard (bound to contractHash + commitSha + acEvidence)
    MCP-->>Agent: Return Verification Verdict and Violation List

    Note over JiraWF,Gate: Phase 3 - Mid-Sprint Drift & Post-Flight Workflow Gate
    JiraWF->>Gate: Execute Validator on Transition to Done
    Gate->>Props: GET specgate.contract & specgate.scorecard
    alt Contract == READY && Scorecard == PASS && contractHash Matches
        Gate-->>JiraWF: Allow Transition (result = true)
    else STALE, CONFLICT_PENDING, Hash Mismatch, FAIL, or Missing
        Gate-->>JiraWF: Block Transition (result = false + Violation/Drift Summary)
    end
```

---

## 4. State Persistence & Security Boundaries

### Jira Entity Property Keys (32 KB Budget Per Property)
The current workflow state is scoped per Jira issue via `/rest/api/3/issue/{issueKey}/properties/{propertyKey}`. PostgreSQL retains audit records and long-term memory. Raw diffs are **never** stored in Entity Properties; violation diagnostics are capped and summarized to stay well under Jira's 32 KB per-property ceiling:

* `specgate.contract`: Stores the compiled Context Contract JSON (split into `guardrails[]` and `acceptanceCriteria[]`), SHA-256 `contractHash`, source fingerprint, timestamp, and resolution status (`READY`, `STALE`, or `CONFLICT_PENDING`).
* `specgate.scorecard`: Stores the latest deterministic audit result (`PASS`, `FAIL`, or `INVALIDATED`), `contractHash` at verification time, `commitSha`, `prUrl` (optional), diff SHA-256 `diffHash`, AC traceability `acEvidence[]`, evaluated rule counts, and capped line-level violation diagnostics.
* `specgate.conflicts`: Stores unresolved specification contradictions or agent-reported ambiguities raised via `flag_context_conflict`.

### Trust & Authentication Boundaries
* **Atlassian Product Access:** Executed via Forge OAuth 2.0 scopes (`read:jira-work`, `write:jira-work`, `read:confluence-content.all`).
* **External MCP Clients:** Authenticated via Atlassian OAuth 2.1 through the `rovo:mcp` gateway (single `rovo:mcp` module per app with `app.rovo` metadata, executing strictly `asUser()` with Admin tool opt-in); external agents never receive raw Jira API credentials.
* **Forge-to-Go Worker Bridge:** Every outbound HTTP request from Forge to the Go Verification Engine is signed with an `X-SpecGate-Signature` HMAC-SHA256 header and timestamp nonce to prevent unauthorized external calls.

---

## 5. Deterministic Conflict Precedence & Reliability Guardrails

### 4-Tier Authority & Recency Hierarchy
When extracting rules across multiple Atlassian sources, SpecGate resolves collisions deterministically in the following order:
1. **Tier 1 (Highest):** Explicit human conflict resolutions saved in the SpecGate Issue Panel.
2. **Tier 2:** Linked active JSM Production Incident constraints (`causes` or `is blocked by` issue links).
3. **Tier 3:** Jira Issue Description and Comments, ordered strictly by **Changelog / creation timestamp** (newest timestamp overrides older entries on direct key or protocol collisions).
4. **Tier 4 (Baseline):** Linked Confluence ADRs and architectural runbooks.

### Execution & Testing Safeguards
* **Zero-Config Judge Mode:** The `jira:issuePanel` provides a **Load Sample PR Diff** action alongside a raw diff paste box so evaluators can run the full Compile -> Verify -> Block/Pass loop on a clean Jira site without external repository setup.
* **Automatic In-Process Fallback:** Outbound calls to the Go Verification Engine enforce a 3-second timeout. If the external service is unreachable, Forge executes `FallbackEval` in-process so workflow transitions and MCP tool calls never fail due to network errors.
* **Hard Token Budget:** `token-budgeter.ts` enforces a 1,500-token ceiling on serialized Context Contracts by deduplicating repeated rules and truncating low-priority informational context while preserving all mandatory constraints and forbidden patterns.
