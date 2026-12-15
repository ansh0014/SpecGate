# `services/verifier/` — Deterministic Diff, Guardrail & AST Engine (Go)

## What This Service Does
`services/verifier/` is the **stateless deterministic Verification Plane** written in Go:
- Parses unified Git diffs into structured file hunks with exact added/removed line numbers.
- Evaluates compiled **Context Contract** guardrails deterministically:
  - `FORBID_IMPORT` / `FORBID_PATTERN` / `FORBID_CONFIG` (checked strictly on added lines)
  - `REQUIRE_PATH` / `REQUIRE_TEST` / `ALLOWED_DIRS` (checked on touched file paths)
- Supports **full-file Go AST checks** (`go/parser` + `go/ast`) when full source files are supplied via the local CLI or PR fetch.
- Computes SHA-256 `diffHash`, writes audit records to PostgreSQL, and returns a compact `ConfidenceScorecard` bound to `contractHash` and `commitSha`.

## Folder Breakdown
- `cmd/server/main.go` — Internal HTTP worker (`:8081`) called by `gateway/`.
- `cmd/cli/main.go` — Standalone `specgate` CLI reusing `internal/engine` locally or in CI.
- `internal/config/config.go` — Port, Postgres DSN, max violation cap.
- `internal/routes/routes.go` — `/v1/verify`, `/health`.
- `internal/handlers/` — HTTP request validation & JSON encoding.
- `internal/services/verify.go` — Orchestrates diff parsing, rule evaluation, hashing, and DB audit logging.
- `internal/engine/` — `diff.go` (unified diff parser), `rules.go` (guardrail evaluator), `ast.go` (Go AST analyzer).
- `internal/repo/` — `db.go`, `scorecard.go` (Postgres audit persistence).
- `internal/types/` — `contract.go`, `scorecard.go` matching `shared/schemas/`.
- `tests/` — `diff_test.go`, `engine_test.go`.

---

## Boilerplate

### `internal/types/contract.go`
```go
package types

type GuardrailRule struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	Pattern    string `json:"pattern"`
	Severity   string `json:"severity"`
	SourceTier int    `json:"sourceTier"`
	SourceRef  string `json:"sourceRef"`
	Rationale  string `json:"rationale,omitempty"`
}

type ContextContract struct {
	IssueKey     string          `json:"issueKey"`
	ContractHash string          `json:"contractHash"`
	Status       string          `json:"status"`
	Guardrails   []GuardrailRule `json:"guardrails"`
}
```

### `internal/engine/diff.go`
```go
package engine

import "strings"

type AddedLine struct {
	File string
	Line int
	Text string
}

type ParsedDiff struct {
	Files      []string
	AddedLines []AddedLine
}

func ParseUnifiedDiff(raw string) ParsedDiff {
	var out ParsedDiff
	var currentFile string
	lineNum := 0

	for _, line := range strings.Split(raw, "\n") {
		if strings.HasPrefix(line, "+++ b/") {
			currentFile = strings.TrimPrefix(line, "+++ b/")
			out.Files = append(out.Files, currentFile)
			continue
		}
		if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
			lineNum++
			out.AddedLines = append(out.AddedLines, AddedLine{
				File: currentFile,
				Line: lineNum,
				Text: strings.TrimPrefix(line, "+"),
			})
		}
	}
	return out
}
```

### `Dockerfile`
```dockerfile
FROM golang:1.27-alpine AS builder
WORKDIR /app
COPY go.mod ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o /verifier ./cmd/server

FROM gcr.io/distroless/static-debian12
COPY --from=builder /verifier /verifier
EXPOSE 8081
ENTRYPOINT ["/verifier"]
```
