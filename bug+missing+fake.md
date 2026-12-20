# SpecGate Code Audit — Bugs, Missing Pieces & Fake/Stubbed Code

> **Audit Scope:** Full read-through of `gateway/`, `services/verifier/`, `services/compiler/`, `forge/`, `migrations/`, `shared/`, `deploy/`, `Makefile`, and `.env.example`.

## Executive Summary — Current Reality Check

| Area | Status | What Actually Works | What's Broken / Empty / Fake |
|---|---|---|---|
| **`services/verifier/` (Go)** | Partial (Core works) | Compiles & passes 2/2 tests; basic diff + rule engine works | `Dockerfile` is 0B; `ast.go`, `repo/db.go`, `repo/scorecard.go` are 1-line stubs; deleted files crash diff parser; multi-line imports missed |
| **`gateway/` (Go)** | Partial (Minimal proxy) | Basic HMAC + `/api/v1/compile` & `/api/v1/verify` proxy | `Dockerfile` is 0B; **7 of 14 `.go` files are 1-line stubs**; no Swarm secrets, no auth, no `/api/v1/memory/*`, rate limiter breaks behind Traefik |
| **`services/compiler/` (Python)** | Mostly Empty | Minimal `/v1/compile` + `/health` regex slice (~150 LOC) | **12 of 24 core files are 0B** (`Dockerfile`, `settings.py`, all `app/memory/*`, all `app/repo/*`); zero DB/`pgvector`/embeddings; hardcoded `status="READY"` |
| **`forge/` (Atlassian Forge)** | Partial (Fails manifest) | Real Jira API & HMAC gateway calls; 6 handlers match `index.ts` | `manifest.yml` fails `@forge/manifest` schema; `fallback.ts` is 0B; no Confluence/JSM fetch; invalid UI Kit 2 props; `driftTrigger` marks `STALE` on *any* issue edit |
| **`migrations/` & `shared/`** | Mostly Done | Valid SQL (`001_vec`, `002_spec`, `003_mem`) & JSON Schemas | `shared/skill/skill.md` is 0B; SQL `CHECK` constraints drift from JSON Schemas; no `updated_at` triggers |
| **`deploy/` & Root** | **100% Empty** | Nothing | Every deploy file (`swarm.yml`, `dev.yml`, `traefik.yml`, `*.sh`, `Makefile`, `.env.example`) is **0 bytes** |

> Also note: `.gocache/` is sitting inside the repo root (`d:\Project-l\SpecGate\.gocache\`). Make sure it is removed and gitignored.

---

## 1. BUGS

### A. `gateway/` (Go)
1. **Docker Swarm startup crash (`gateway/internal/config/config.go:16-19`):** Only reads `os.Getenv("SPECGATE_HMAC_SECRET")`, never `/run/secrets/specgate_hmac_secret`. In Docker Swarm it will immediately `log.Fatal` on boot.
2. **HMAC middleware bugs (`gateway/internal/middleware/hmac.go`):**
   - **Wrong status code (`:20-25`):** Returns `413` on *any* `io.ReadAll` error instead of checking `errors.As(err, &maxBytesErr)`.
   - **Method & path not signed (`:39-40`):** Signs only `ts + "." + body`, allowing a valid signature from one route to be replayed on another.
   - **`abs(math.MinInt64)` overflow (`:29,49-53`):** Wraps negative and bypasses the 300s freshness window.
   - **No replay protection (`:29`):** Identical signed requests can be replayed within ±300s.
3. **Rate limiter broken behind Traefik (`gateway/internal/middleware/ratelimit.go`):**
   - Keys on `r.RemoteAddr` (`:24-27`), ignoring `X-Forwarded-For` / tenant ID — behind Traefik, every client shares one 120 req/min bucket.
   - Unbounded map growth if >10k unique IPs arrive within 1 minute (`:29-35`); in-memory only (breaks with `replicas: 2`).
   - Exempts *any* HTTP method on `/health` (`:20`), while `hmac.go:16` only exempts `GET /health`.
4. **Broken upstream forwarder (`gateway/internal/clients/compiler.go`):**
   - Hardcoded `Timeout: 5s` (`:10`) conflicts with `cmd/main.go:17` (`WriteTimeout: 15s`) and will cut off `/v1/compile`.
   - Strips query string (`:13`) and all incoming headers (`Authorization`, `X-Tenant-Id`, trace headers) (`:18`).
   - Silently truncates responses at 5 MiB and ignores `io.Copy` errors (`:25-27`).
5. **Go version & module mismatch (`gateway/go.mod:1,3`):** `go 1.27.0` breaks standard Docker `golang` base images; module path `github.com/specgate/specgate/gateway` mismatches `gateway/README.md`.

### B. `services/verifier/` (Go)
1. **Deleted files crash diff parser (`internal/engine/diff.go:41-45`):** `+++ /dev/null` clears `file = ""`, and the immediately following `@@ ... @@` hunk fails with `"hunk has no destination file"`. Any Git diff deleting a file breaks verification.
2. **Broken hunk tracking (`internal/engine/diff.go:10,43-66`):** Ignores hunk line counts; `inHunk` never resets until `diff --git `; added lines starting with `++ b/` corrupt `file` state (`:35-42,57`); quoted paths (`"b/a b.go"`), `diff -u` timestamps, and renamed/mode-only/binary diffs fail.
3. **`FORBID_IMPORT` misses multi-line imports & false-positives (`internal/engine/rules.go:36-42`):**
   - Misses Go `import (\n\t"pkg"\n)` blocks, dynamic `import("pkg")`, and multi-line JS/TS `} from "pkg"`.
   - Uses `strings.Contains`, so forbidding `"os"` false-positives on `"axios"` or comments.
4. **Broken `**` glob matching (`internal/engine/rules.go:12-20`):** Only handles trailing `/**`; patterns like `**/*.test.ts` or `**/test/*.go` fail, and invalid glob syntax errors are silently swallowed (`:19`).
5. **Violation cap returns HTTP 422 instead of `FAIL` scorecard (`internal/engine/rules.go:29-34,81-83`):** Exceeding 100 violations returns an error instead of a capped `FAIL` `Scorecard` JSON.
6. **Missing input validation & wrong HTTP status codes (`internal/services/verify.go:16-31`, `internal/handlers/verify.go:14-31`):**
   - Never validates `contractHash`, `sourceFingerprint`, `compiledAt`, `prUrl`, `sourceTier`, or `sourceRef`.
   - Returns plain-text `http.Error` instead of JSON; oversized bodies return `400` instead of `413`; all verify errors conflated to `422`.

### C. `services/compiler/` (Python)
1. **JSON Schema violation (`app/routes/compile.py:9`, `app/types/contract.py:20,26`):** Missing `response_model_exclude_none=True`, so `rationale: null` and `sourceRef: null` are serialized — violating `shared/schemas/contract.json` (`"type": "string"`).
2. **Pydantic validation gaps (`app/types/contract.py:13-48`):** No `populate_by_name=True` and no `min_length=1`, allowing empty strings that violate `shared/schemas/contract.json`.
3. **Timezone-dependent sorting & fingerprinting (`app/services/resolver.py:23`):** Calls `.timestamp()` on naive datetimes without normalizing to UTC.
4. **ADF parser crashes & line-joining bugs (`app/services/adf.py:9-14`):** `node.get("content", [])` throws `TypeError` when `"content": null`; drops `hardBreak` newlines (breaking line-anchored regexes) and merges `tableCell` text.
5. **Token budgeter checks bytes, not tokens (`app/services/budget.py:6-11`):** Rejects at `24_000` bytes (~6,000 tokens, 4× the 1,500-token spec) with HTTP 422 instead of counting tokens and pruning low-tier rules.
6. **SQL tenant mismatch (`app/types/contract.py:45-47`):** `CompileRequest` has no `tenantId`, whereas `contracts.tenant_id`, `conflicts.tenant_id`, and `memory_chunks.tenant_id` are `NOT NULL` in SQL migrations.
7. **Unused & mismatched `Conflict` model (`app/types/conflict.py:4-10`):** Missing `resolution`, `resolvedBy`, `resolvedAt`, and uses `str` instead of `Literal["OPEN", "RESOLVED"]` / `datetime`.

### D. `forge/` (Atlassian Forge)
1. **`forge/manifest.yml` fails `@forge/manifest` validation (`VALID: false`):**
   - `manifest.yml:5-8`: `app.rovo` (`tag`, `description`, `keywords`) fails schema (`additionalProperties`) and contradicts `forge/README.md` (`app.rovo.name`).
   - `manifest.yml:19-25`: `modules.rovo:mcp` uses `tools:` (line 22) whereas `forge/README.md:41` uses `actions:`.
   - `manifest.yml:26-66`: Every `action` input (`issueKey`, `unifiedDiff`, `commitSha`, `details`) is missing the **required** `description` field.
   - `manifest.yml:4` uses `nodejs24.x` while `forge/package.json:12` targets `@types/node: ^22.0.0`.
2. **Invalid UI Kit 2 props (`forge/src/ui/index.tsx:48-49`):** `<Textfield label="..." />` and `<TextArea label="..." />` use UI Kit 1 `label` props; `@forge/react` v11 requires separate `<Label labelFor="...">` components.
3. **Corrupted `forge/node_modules` (`forge/package.json:5`):** `npm run typecheck` fails (`'tsc' is not recognized` — missing `.bin` shims), and `@atlaskit/forge-react-types` is truncated so `TextfieldProps`/`TextAreaProps` silently resolve to `any`.
4. **Over-broad `driftTrigger` breaks normal Jira workflows (`forge/src/routes/triggers.ts:3-11`):** Marks the contract `STALE` and invalidates `PASS` on *every* `avi:jira:updated:issue` and `avi:jira:commented:issue` event without checking `changelog.items` — changing assignee, labels, priority, or status immediately invalidates the contract.
5. **Unhandled exceptions in `workflowValidator` (`forge/src/routes/validator.ts:5`):** No `try/catch` around Jira property reads; API errors throw instead of returning `{ result: false, errorMessage }`.
6. **MCP & panel edge-case bugs (`forge/src/routes/mcp.ts`, `panel.ts`, `ui/index.tsx`):**
   - `mcpGetContract` (`mcp.ts:39-41`) returns `STALE` contracts without recompiling and omits open conflicts when `CONFLICT_PENDING`.
   - `panel.ts:7,11` coerces missing `issueKey` to `"undefined"`.
   - `ui/index.tsx:27` sets `scorecard` to `null` after compile, while `mcp.ts:34-35` actually writes `INVALIDATED` (or keeps `FAIL`).
   - `props.ts:16` throws on >24 KB with no pruning/truncation; unbounded conflict appends will permanently brick an issue.
   - `gateway.ts:19-21` uses `AbortSignal.timeout(3000)` with no fallback and swallows upstream error bodies.
7. **TypeScript schema drift (`forge/src/types/contract.ts:1-33`):** `Scorecard` is missing `rulesEvaluated: number`; `Guardrail` is missing `rationale?: string`; `Conflict` type does not exist.

### E. `migrations/` & `shared/`
1. **SQL `CHECK` constraints drift from JSON Schemas (`migrations/002_spec.up.sql`):**
   - `contracts_payload_fields` (`:13-20`) omits `sourceFingerprint`.
   - `scorecards_payload_fields` (`:44-52`) omits `rulesEvaluated`, `criticalFailures`, `warnings`, `violations`, and `acEvidence`.
   - `conflicts` (`:67-80`) has no payload `CHECK` constraint and no FK to `contracts`.
2. **No `updated_at` triggers:** `contracts.updated_at` (`002_spec.up.sql:11`) and `memory_chunks.updated_at` (`003_mem.up.sql:11`) never auto-update.

---

## 2. MISSING

### Empty 0-Byte Files (24 core files!)
- **Deploy & Root (8):** `deploy/swarm.yml`, `deploy/dev.yml`, `deploy/traefik/traefik.yml`, `deploy/scripts/init.sh`, `deploy/scripts/migrate.sh`, `deploy/scripts/deploy.sh`, `Makefile`, `.env.example`
- **Dockerfiles (3):** `gateway/Dockerfile`, `services/verifier/Dockerfile`, `services/compiler/Dockerfile`
- **Shared (1):** `shared/skill/skill.md`
- **Python Compiler (11):** `app/config/settings.py`, `app/routes/memory.py`, `app/handlers/memory.py`, `app/memory/chunk.py`, `app/memory/embed.py`, `app/memory/index.py`, `app/memory/recall.py`, `app/repo/db.py`, `app/repo/contract.py`, `app/repo/memory.py`, `app/types/memory.py`, `tests/test_memory.py`
- **Forge (1):** `forge/src/services/fallback.ts`

### Missing Core Features
- **Zero PostgreSQL / `pgvector` / Embedding integration anywhere:** Neither Go `verifier` nor Python `compiler` connects to Postgres, runs migrations, generates embeddings, or queries `memory_chunks`.
- **Missing `/api/v1/memory/ingest` & `/api/v1/memory/search`** in both `gateway/` and `services/compiler/`.
- **Missing Go AST analyzer** (`services/verifier/internal/engine/ast.go` is empty) and `VerifyRequest` has no field for full source files.
- **Missing Confluence & JSM/Epic ingestion** in `forge/src/routes/mcp.ts` (and `read:confluence-content.all` is missing from `forge/manifest.yml`).
- **Missing Forge UI features:** Conflict resolution cards, `acEvidence` table, Zero-Config Judge Mode sample diffs, loading states, and full scorecard metadata.
- **Missing Auth & Operational Middleware** in `gateway/`: no `auth.go`, no graceful shutdown, no request logging/ID, no panic recovery, no CORS.
- **Missing Tests:** 0 tests in `gateway/`, 0 tests in `forge/`, only 1 unit test in `services/compiler/`, only 2 unit tests in `services/verifier/`.

---

## 3. FAKE / STUBBED / HARDCODED CODE

1. **10 package-only 1-line Go stub files** (contain only `package <name>`, zero logic):
   - `gateway/internal/clients/verifier.go`
   - `gateway/internal/handlers/{compile,health,memory,verify}.go`
   - `gateway/internal/middleware/auth.go`
   - `gateway/internal/types/dto.go`
   - `services/verifier/internal/engine/ast.go`
   - `services/verifier/internal/repo/{db,scorecard}.go`
2. **Hardcoded `status="READY"` (`services/compiler/app/handlers/compile.py:23`):** `CONFLICT_PENDING` and `STALE` can never be produced by the compiler.
3. **Fake "4-Tier Conflict Resolver" (`services/compiler/app/services/resolver.py:10-53`):** Just 2 regexes (`RULE`, `AC`) + exact `(kind, pattern)` deduplication; hardcodes `severity="CRITICAL"` and `rationale=None`; never detects actual contradictions.
4. **Fake `FORBID_CONFIG` rule (`services/verifier/internal/engine/rules.go:43-52`):** Plain regex alias for `FORBID_PATTERN` with zero config-file awareness.
5. **Hardcoded `tier: 3` for all Jira sources (`forge/src/routes/mcp.ts:13,24`):** Both description and all comments are forced to tier 3, flattening the 4-tier hierarchy.
6. **Hardcoded placeholder Forge config (`forge/manifest.yml:2,18,105`):** Dummy `REPLACE_WITH_FORGE_APP_ID`, dummy `https://api.specgate.example.com` egress URL (blocks real gateway calls), sample Atlassian icon.
7. **Hardcoded `sourceRefs: []` (`forge/src/routes/mcp.ts:60`):** `mcpFlagConflict` always writes an empty array.
8. **Static `/health` endpoints everywhere (`gateway`, `verifier`, `compiler`):** Always return `200 {"status":"ok"}` without checking downstream services or Postgres.
9. **Generic proxy masquerading as typed clients (`gateway/internal/clients/compiler.go:12-28`):** Single untyped `Forward()` used for both compiler and verifier.

---

## Recommended Fix Priority (Fastest Path to Real End-to-End)

1. **Fix `forge/manifest.yml` + `ui/index.tsx` + `triggers.ts` + `fallback.ts`** so Forge passes `forge lint`, stops invalidating on every field edit, and has a working offline fallback.
2. **Fix `services/verifier/internal/engine/diff.go` & `rules.go`** (deleted files, multi-line imports, `**` globs, capped `FAIL` scorecard instead of 422).
3. **Fix `gateway/`** (Swarm secrets, Traefik `X-Forwarded-For` rate limiting, method+path HMAC, timeouts, `/api/v1/memory/*` route).
4. **Implement DB + `pgvector` + real conflict detection in `services/compiler/`** (`app/repo/*`, `app/memory/*`, `app/config/settings.py`, `response_model_exclude_none=True`).
5. **Write the 0-byte `deploy/` files, `Dockerfile`s, `shared/skill/skill.md`, and `.env.example`** so `docker compose` / Swarm actually builds and boots.
