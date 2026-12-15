# `gateway/` — Edge API Gateway (Go)

## What This Service Does
`gateway/` is the **single public entry point** into the DigitalOcean Docker Swarm backend:
- Receives signed requests from **Atlassian Forge** (`forge/`) and future web clients (`frontend/`).
- Enforces **HMAC-SHA256 signature verification** (`X-SpecGate-Signature` + replay-window `X-SpecGate-Timestamp`), API/OAuth auth, and per-tenant rate limiting.
- Routes traffic over the private Docker Swarm overlay network to:
  - `services/verifier` (Go deterministic diff/AST engine)
  - `services/compiler` (Python context compiler & `pgvector` long-term memory)

## Folder Breakdown
- `cmd/main.go` — HTTP server boot, graceful shutdown, dependency wiring.
- `internal/config/config.go` — Reads env vars and Docker Swarm secrets (`/run/secrets/*`).
- `internal/middleware/` — `hmac.go`, `auth.go`, `ratelimit.go`.
- `internal/routes/routes.go` — Registers `/health`, `/api/v1/compile`, `/api/v1/verify`, `/api/v1/memory/*`.
- `internal/handlers/` — Thin HTTP handlers (`compile.go`, `verify.go`, `memory.go`, `health.go`).
- `internal/clients/` — Typed internal HTTP clients calling `http://verifier:8081` and `http://compiler:8082`.
- `internal/types/dto.go` — Gateway request/response DTOs matching `shared/schemas/`.

---

## Boilerplate

### `cmd/main.go`
```go
package main

import (
	"log"
	"net/http"
	"time"

	"github.com/specgate/gateway/internal/config"
	"github.com/specgate/gateway/internal/routes"
)

func main() {
	cfg := config.Load()
	mux := routes.NewRouter(cfg)

	srv := &http.Server{
		Addr:         ":" + cfg.Port,
		Handler:      mux,
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 15 * time.Second,
	}

	log.Printf("specgate-gateway listening on :%s", cfg.Port)
	log.Fatal(srv.ListenAndServe())
}
```

### `internal/middleware/hmac.go`
```go
package middleware

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
)

func VerifyHMAC(secret string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sig := r.Header.Get("X-SpecGate-Signature")
		ts := r.Header.Get("X-SpecGate-Timestamp")
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "invalid body", http.StatusBadRequest)
			return
		}
		r.Body = io.NopCloser(bytes.NewBuffer(body))

		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(ts + "."))
		mac.Write(body)
		expected := hex.EncodeToString(mac.Sum(nil))

		if !hmac.Equal([]byte(sig), []byte(expected)) {
			http.Error(w, "invalid signature", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}
```

### `Dockerfile`
```dockerfile
FROM golang:1.27-alpine AS builder
WORKDIR /app
COPY go.mod ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o /gateway ./cmd

FROM gcr.io/distroless/static-debian12
COPY --from=builder /gateway /gateway
EXPOSE 8080
ENTRYPOINT ["/gateway"]
```
