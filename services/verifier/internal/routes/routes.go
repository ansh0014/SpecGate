package routes

import (
	"net/http"

	"github.com/specgate/specgate/services/verifier/internal/handlers"
	"github.com/specgate/specgate/services/verifier/internal/repo"
)

func NewRouter(store *repo.Store) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", handlers.Health(store))
	mux.HandleFunc("POST /v1/verify", handlers.Verify(store))
	return mux
}
