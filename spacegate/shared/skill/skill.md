# SpecGate Agent Skill (`skill.md`)

Use SpecGate's 3 `rovo:mcp` tools instead of calling dozens of raw Jira/Confluence read endpoints.

## Workflow

1. **Before writing code — fetch the compiled contract:**
   Call `get_context_contract(issueKey)` once.
   - Read every rule in `guardrails[]` (`FORBID_IMPORT`, `FORBID_PATTERN`, `FORBID_CONFIG`, `REQUIRE_PATH`, `REQUIRE_TEST`, `ALLOWED_DIRS`).
   - Read every item in `acceptanceCriteria[]`.
   - If `status` is `CONFLICT_PENDING`, stop and ask the engineer to resolve the conflict in Jira before coding.

2. **If you discover a spec contradiction while coding:**
   Call `flag_context_conflict(issueKey, details)` immediately instead of guessing.

3. **Before opening a PR or transitioning the Jira ticket to Done:**
   Generate your unified diff and commit SHA:
   ```bash
   git diff main...HEAD
   git rev-parse HEAD
   ```
   Call `verify_diff_against_contract(issueKey, unifiedDiff, commitSha, prUrl?)`.
   - If `verdict == "FAIL"`, fix every `CRITICAL` violation reported in `violations[]` and re-run `verify_diff_against_contract` until `verdict == "PASS"`.
   - Jira's `jira:workflowValidator` will block moving the issue to `Done` until `contract.status == "READY"` and `scorecard.verdict == "PASS"` with a matching `contractHash`.
