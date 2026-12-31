package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/specgate/specgate/services/verifier/internal/store"
	"github.com/specgate/specgate/services/verifier/internal/verifier"
	"github.com/specgate/specgate/shared/go/types"
)

const (
	healthCheckTimeout = 2 * time.Second
	maxVerifyBodyBytes = 5 << 20
)

func NewHandler(pool *verifier.Pool, dbStore *store.Store) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", handleHealth(dbStore))
	mux.HandleFunc("POST /v1/verify", handleVerify(pool, dbStore))
	return mux
}

func handleHealth(dbStore *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), healthCheckTimeout)
		defer cancel()

		if err := dbStore.Health(ctx); err != nil {
			writeError(w, types.APIError{
				Code:    "UPSTREAM_UNAVAILABLE",
				Message: "database unavailable",
				Status:  http.StatusServiceUnavailable,
			})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}

func handleVerify(pool *verifier.Pool, dbStore *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxVerifyBodyBytes)
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()

		var request types.VerifyRequest
		if err := decoder.Decode(&request); err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				writeError(w, types.APIError{Code: "PAYLOAD_TOO_LARGE", Message: "request body exceeds 5 MiB", Status: http.StatusRequestEntityTooLarge})
				return
			}
			writeError(w, types.APIError{Code: "INVALID_REQUEST", Message: err.Error(), Status: http.StatusBadRequest})
			return
		}

		var trailing any
		if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
			writeError(w, types.APIError{Code: "INVALID_REQUEST", Message: "request must contain one JSON object", Status: http.StatusBadRequest})
			return
		}

		if request.Mode == "" || request.Mode == "AUTHORITATIVE" {
			if err := dbStore.CheckPolicyRevision(r.Context(), request.TenantID, request.Contract.RepositoryID, request.Contract.PolicyRevision); err != nil {
				var apiError types.APIError
				if errors.As(err, &apiError) {
					writeError(w, apiError)
					return
				}
				log.Printf("policy revision check failed: %v", err)
				writeError(w, types.APIError{Code: "UPSTREAM_UNAVAILABLE", Message: "policy revision check failed", Status: http.StatusServiceUnavailable})
				return
			}
		}

		scorecard, err := pool.Submit(r.Context(), request)
		if err != nil {
			var apiError types.APIError
			if errors.As(err, &apiError) {
				writeError(w, apiError)
				return
			}
			writeError(w, types.APIError{Code: "INVALID_REQUEST", Message: err.Error(), Status: http.StatusUnprocessableEntity})
			return
		}

		if err := dbStore.SaveScorecard(r.Context(), request.TenantID, scorecard); err != nil {
			log.Printf("scorecard persistence failed: %v", err)
			writeError(w, types.APIError{Code: "UPSTREAM_UNAVAILABLE", Message: "scorecard persistence failed", Status: http.StatusServiceUnavailable})
			return
		}

		writeJSON(w, http.StatusOK, scorecard)
	}
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		log.Printf("response encode failed: %v", err)
	}
}

func writeError(w http.ResponseWriter, apiErr types.APIError) {
	writeJSON(w, apiErr.Status, apiErr)
}
