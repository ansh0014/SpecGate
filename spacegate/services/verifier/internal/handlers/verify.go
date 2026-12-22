package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"

	"github.com/specgate/specgate/services/verifier/internal/repo"
	"github.com/specgate/specgate/services/verifier/internal/services"
	"github.com/specgate/specgate/shared/go/types"
)

const maxVerifyBodyBytes = 5 << 20

func Verify(store *repo.Store) http.HandlerFunc {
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

		scorecard, err := services.Verify(request)
		if err != nil {
			var apiError types.APIError
			if errors.As(err, &apiError) {
				writeError(w, apiError)
				return
			}
			writeError(w, types.APIError{Code: "INVALID_REQUEST", Message: err.Error(), Status: http.StatusUnprocessableEntity})
			return
		}

		if err := store.SaveScorecard(r.Context(), request.TenantID, scorecard); err != nil {
			writeError(w, types.APIError{Code: "UPSTREAM_UNAVAILABLE", Message: "scorecard persistence failed", Status: http.StatusServiceUnavailable})
			log.Printf("scorecard persistence failed: %v", err)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(scorecard); err != nil {
			log.Printf("verify response write failed: %v", err)
		}
	}
}

func writeError(w http.ResponseWriter, apiErr types.APIError) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(apiErr.Status)
	if err := json.NewEncoder(w).Encode(apiErr); err != nil {
		log.Printf("error response write failed: %v", err)
	}
}
