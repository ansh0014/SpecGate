package handlers

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"time"

	"github.com/specgate/specgate/services/verifier/internal/repo"
	"github.com/specgate/specgate/shared/go/types"
)

const healthCheckTimeout = 2 * time.Second

func Health(store *repo.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), healthCheckTimeout)
		defer cancel()

		if err := store.Health(ctx); err != nil {
			writeError(w, types.APIError{
				Code:    "UPSTREAM_UNAVAILABLE",
				Message: "database unavailable",
				Status:  http.StatusServiceUnavailable,
			})
			return
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]string{"status": "ok"}); err != nil {
			log.Printf("health response write failed: %v", err)
		}
	}
}
