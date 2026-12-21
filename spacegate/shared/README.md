# `shared/` — Canonical Contracts, Constants & Agent Skill

## What This Folder Does
`shared/` is the **single source of truth** across all runtimes in SpecGate:
- **Go** (`gateway/`, `services/verifier/`)
- **Python** (`services/compiler/`)
- **TypeScript** (`forge/`, future `frontend/`)

All services validate against the JSON Schemas and enums defined here so field names, statuses, and rule types never drift across languages.

## Folder Breakdown
- `schemas/contract.json` — Context Contract schema (`guardrails[]`, `acceptanceCriteria[]`, `contractHash`, `status`).
- `schemas/scorecard.json` — Confidence Scorecard schema (`verdict`, `commitSha`, `diffHash`, `contractHash`, `violations[]`, `acEvidence[]`).
- `schemas/conflict.json` — Unresolved or human-resolved specification contradiction record.
- `schemas/memory.json` — Long-term memory chunk & embedding metadata record.
- `constants/rules.json` — Allowed guardrail rule types and severity enums.
- `constants/errors.json` — Standardized cross-service error codes.
- `skill/skill.md` — Thin drop-in client adapter instructing Claude Code, Cursor, and Codex to call SpecGate's 3 `rovo:mcp` tools instead of raw Jira endpoints.

---

## Boilerplate

### `schemas/contract.json`
```json
{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "title": "ContextContract",
  "type": "object",
  "required": ["issueKey", "contractHash", "status", "guardrails", "acceptanceCriteria", "compiledAt"],
  "properties": {
    "issueKey": { "type": "string" },
    "contractHash": { "type": "string", "description": "SHA-256 hash of canonical rules" },
    "status": { "type": "string", "enum": ["READY", "STALE", "CONFLICT_PENDING"] },
    "guardrails": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["id", "type", "pattern", "severity", "sourceTier", "sourceRef"],
        "properties": {
          "id": { "type": "string" },
          "type": {
            "type": "string",
            "enum": ["FORBID_IMPORT", "FORBID_PATTERN", "REQUIRE_PATH", "REQUIRE_TEST", "ALLOWED_DIRS", "FORBID_CONFIG"]
          },
          "pattern": { "type": "string" },
          "severity": { "type": "string", "enum": ["CRITICAL", "WARNING"] },
          "sourceTier": { "type": "integer", "minimum": 1, "maximum": 4 },
          "sourceRef": { "type": "string" },
          "rationale": { "type": "string" }
        }
      }
    },
    "acceptanceCriteria": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["id", "description"],
        "properties": {
          "id": { "type": "string" },
          "description": { "type": "string" }
        }
      }
    },
    "compiledAt": { "type": "string", "format": "date-time" }
  }
}
```

### `schemas/scorecard.json`
```json
{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "title": "ConfidenceScorecard",
  "type": "object",
  "required": ["issueKey", "verdict", "contractHash", "commitSha", "diffHash", "engine", "verifiedAt"],
  "properties": {
    "issueKey": { "type": "string" },
    "verdict": { "type": "string", "enum": ["PASS", "FAIL", "INVALIDATED"] },
    "contractHash": { "type": "string" },
    "commitSha": { "type": "string" },
    "prUrl": { "type": "string" },
    "diffHash": { "type": "string" },
    "engine": { "type": "string", "enum": ["go-verifier", "forge-fallback"] },
    "rulesEvaluated": { "type": "integer" },
    "criticalFailures": { "type": "integer" },
    "warnings": { "type": "integer" },
    "violations": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["ruleId", "severity", "file", "message"],
        "properties": {
          "ruleId": { "type": "string" },
          "severity": { "type": "string", "enum": ["CRITICAL", "WARNING"] },
          "file": { "type": "string" },
          "line": { "type": "integer" },
          "message": { "type": "string" }
        }
      }
    },
    "verifiedAt": { "type": "string", "format": "date-time" }
  }
}
```
