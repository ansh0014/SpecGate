package routes

import (
	"net/http"

	"github.com/specgate/specgate/services/api-gateway/internal/clients"
	"github.com/specgate/specgate/services/api-gateway/internal/config"
	"github.com/specgate/specgate/services/api-gateway/internal/middleware"
)

func NewRouter(cfg config.Config) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	mux.HandleFunc("POST /api/v1/compile", func(w http.ResponseWriter, r *http.Request) {
		clients.Forward(w, r, cfg.CompilerURL, "/v1/compile")
	})
	mux.HandleFunc("POST /api/v1/verify", func(w http.ResponseWriter, r *http.Request) {
		clients.Forward(w, r, cfg.VerifierURL, "/v1/verify")
	})
	mux.HandleFunc("POST /api/v1/memory/ingest", func(w http.ResponseWriter, r *http.Request) {
		clients.Forward(w, r, cfg.CompilerURL, "/v1/memory/ingest")
	})
	mux.HandleFunc("POST /api/v1/memory/search", func(w http.ResponseWriter, r *http.Request) {
		clients.Forward(w, r, cfg.CompilerURL, "/v1/memory/search")
	})
	return middleware.RateLimit(middleware.VerifyHMAC(cfg.HMACSecret, mux))
}
