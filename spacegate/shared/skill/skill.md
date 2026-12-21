# SpecGate Agent Skill (`skill.md`)

Use SpecGate's 3 local MCP tools (`specgate mcp`) instead of reading raw repository docs manually.

## Workflow

1. **Before writing code — fetch the compiled Context Contract:**
   Call `get_context_contract(repo, scope)` once.
   - Read every rule in `guardrails[]` (`FORBID_IMPORT`, `FORBID_PATTERN`, `FORBID_CONFIG`, `REQUIRE_PATH`, `REQUIRE_TEST`, `ALLOWED_DIRS`).
   - Read every item in `acceptanceCriteria[]` and any `[ADVISORY]` items in `advisoryLessons[]`.
   - If `status` is `CONFLICT_PENDING`, stop and ask the developer to resolve the conflict before editing code.

2. **If you discover a spec contradiction while coding:**
   Call `flag_context_conflict(repo, details)` immediately instead of guessing.

3. **Before committing or opening a PR:**
   Generate your unified diff and commit SHA:
   ```bash
   git diff origin/main...HEAD
   git rev-parse HEAD
   ```
   Call `verify_diff_against_contract(repo, unifiedDiff, commitSha)`.
   - If `verdict == "FAIL"`, fix every `CRITICAL` violation in `violations[]` and re-run verification until `verdict == "PASS"`.
   - `specgate verify --base origin/main` (local `pre-push` and CI PR check) enforces the gate automatically.
