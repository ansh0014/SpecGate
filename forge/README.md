# `forge/` — Atlassian Forge Control Plane

## What This App Does
`forge/` runs natively inside **Atlassian Cloud** (Node.js/TypeScript runtime, required by Forge) and connects Jira + Confluence + Rovo MCP to your DigitalOcean Swarm backend (`gateway/`):
- **`jira:issuePanel` (`src/ui/index.tsx`):** Displays contract status (`READY`/`STALE`/`CONFLICT_PENDING`), conflict resolution cards, AC traceability, Zero-Config Judge Mode sample diffs, and the Confidence Scorecard.
- **`rovo:mcp` (`src/routes/mcp.ts`):** Exposes 3 high-signal MCP tools (`get_context_contract`, `verify_diff_against_contract`, `flag_context_conflict`) under `asUser()` permissions.
- **Drift Watcher Triggers (`src/routes/triggers.ts`):** Listens to `avi:jira:updated:issue` and `avi:jira:commented:issue`, marking contracts `STALE` and invalidating old `PASS` scorecards on mid-sprint edits.
- **`jira:workflowValidator` (`src/routes/validator.ts`):** Blocks transitioning an issue to `Done` unless `contract.status === 'READY'`, `scorecard.verdict === 'PASS'`, and `scorecard.contractHash === contract.contractHash`.
- **Offline Fallback (`src/services/fallback.ts`):** If `gateway/` is unreachable (>3s timeout), runs deterministic diff evaluation in-process so Jira transitions and MCP tools never break.

## Folder Breakdown
- `manifest.yml` — Forge modules (`app.rovo`, `rovo:mcp`, `action`, `jira:issuePanel`, `jira:workflowValidator`, `trigger`, `permissions`).
- `src/index.ts` — Exports all Forge handlers.
- `src/routes/` — `mcp.ts`, `validator.ts`, `triggers.ts`, `panel.ts`.
- `src/services/` — `gateway.ts` (HMAC-signed calls to DigitalOcean `gateway/`), `fallback.ts` (in-process TS diff evaluator).
- `src/storage/props.ts` — Jira Entity Property helper (`specgate.contract`, `specgate.scorecard`, `specgate.conflicts`, 32 KB ceiling).
- `src/types/contract.ts` — Types matching `shared/schemas/`.
- `src/ui/index.tsx` — Forge UI Kit Issue Panel.

---

## Boilerplate

### `manifest.yml`
```yaml
app:
  id: ari:cloud:ecosystem::app/REPLACE_WITH_FORGE_REGISTER_ID
  rovo:
    name: "SpecGate"
    description: "Context Compiler and Deterministic PR Gatekeeper for Jira & AI coding agents."

modules:
  jira:issuePanel:
    - key: specgate-panel
      resource: panel-ui
      render: native
      resolver:
        function: panelResolver
      title: SpecGate Contract
      icon: https://developer.atlassian.com/platform/forge/images/icons/issue-panel-icon.svg

  rovo:mcp:
    - key: specgate-mcp
      name: "SpecGate MCP"
      description: "Token-lean context contracts and deterministic diff verification."
      actions:
        - get-context-contract
        - verify-diff-against-contract
        - flag-context-conflict

  action:
    - key: get-context-contract
      name: "Get Context Contract"
      description: "Returns the conflict-resolved, <1500-token Context Contract for a Jira issue."
      function: mcpGetContract
      actionVerb: GET
      inputs:
        issueKey:
          title: "Issue Key"
          type: string
          required: true
          description: "Jira issue key (e.g., PROJ-42)"

    - key: verify-diff-against-contract
      name: "Verify Diff Against Contract"
      description: "Deterministically audits a unified Git diff against the issue's Context Contract."
      function: mcpVerifyDiff
      actionVerb: POST
      inputs:
        issueKey:
          title: "Issue Key"
          type: string
          required: true
          description: "Jira issue key"
        unifiedDiff:
          title: "Unified Diff"
          type: string
          required: true
          description: "Unified git diff output"
        commitSha:
          title: "Commit SHA"
          type: string
          required: true
          description: "Git commit SHA being verified"

    - key: flag-context-conflict
      name: "Flag Context Conflict"
      description: "Flags a newly discovered specification conflict back onto the Jira issue."
      function: mcpFlagConflict
      actionVerb: POST
      inputs:
        issueKey:
          title: "Issue Key"
          type: string
          required: true
          description: "Jira issue key"
        details:
          title: "Conflict Details"
          type: string
          required: true
          description: "Description of the contradiction"

  jira:workflowValidator:
    - key: specgate-workflow-gate
      name: "SpecGate Confidence Gate"
      description: "Blocks transition unless SpecGate contract is READY and scorecard PASS matches contractHash."
      function: workflowValidator

  trigger:
    - key: specgate-drift-watcher
      function: driftTrigger
      events:
        - avi:jira:updated:issue
        - avi:jira:commented:issue

  function:
    - key: panelResolver
      handler: index.panelResolver
    - key: mcpGetContract
      handler: index.mcpGetContract
    - key: mcpVerifyDiff
      handler: index.mcpVerifyDiff
    - key: mcpFlagConflict
      handler: index.mcpFlagConflict
    - key: workflowValidator
      handler: index.workflowValidator
    - key: driftTrigger
      handler: index.driftTrigger

resources:
  - key: panel-ui
    path: src/ui/index.tsx

permissions:
  scopes:
    - read:jira-work
    - write:jira-work
    - read:confluence-content.all
  external:
    fetch:
      backend:
        - "https://api.specgate.example.com"
```

### `src/routes/validator.ts`
```ts
import { getContract, getScorecard } from "../storage/props";

export async function workflowValidator(event: { issue: { key: string } }) {
  const issueKey = event.issue.key;
  const [contract, scorecard] = await Promise.all([
    getContract(issueKey),
    getScorecard(issueKey),
  ]);

  if (!contract) {
    return { result: false, errorMessage: "SpecGate: Compile a Context Contract before closing." };
  }
  if (contract.status !== "READY") {
    return { result: false, errorMessage: `SpecGate: Contract is ${contract.status}. Re-compile or resolve conflicts.` };
  }
  if (!scorecard || scorecard.verdict !== "PASS") {
    return { result: false, errorMessage: "SpecGate: Latest Confidence Scorecard is missing or FAIL." };
  }
  if (scorecard.contractHash !== contract.contractHash) {
    return { result: false, errorMessage: "SpecGate: Scorecard is stale (contractHash mismatch). Re-verify diff." };
  }
  return { result: true };
}
```
