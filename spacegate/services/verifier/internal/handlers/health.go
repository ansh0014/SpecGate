package handlers

import (
	"context"
	"encoding/json"
	"github.com/specgate/specgate/services/verifier/internal/repo"
	"github.com/specgate/specgate/services/verifier/internal/types"
	"net/http"
	"time"
)

func Health(store *repo.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := store.Health(ctx); err != nil {
			writeError(w, types.APIError{Code: "UPSTREAM_UNAVAILABLE", Message: "database unavailable", Status: http.StatusServiceUnavailable})
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	}
}
