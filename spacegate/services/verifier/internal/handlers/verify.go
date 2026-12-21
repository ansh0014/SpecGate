package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/specgate/specgate/services/verifier/internal/repo"
	"github.com/specgate/specgate/services/verifier/internal/services"
	"github.com/specgate/specgate/services/verifier/internal/types"
)

func Verify(store *repo.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 5<<20)
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		var request types.VerifyRequest
		if err := decoder.Decode(&request); err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				writeError(w, types.APIError{Code: "INVALID_REQUEST", Message: "request body exceeds 5 MiB", Status: http.StatusRequestEntityTooLarge})
			} else {
				writeError(w, types.APIError{Code: "INVALID_REQUEST", Message: err.Error(), Status: http.StatusBadRequest})
			}
			return
		}
		var trailing any
		if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
			writeError(w, types.APIError{Code: "INVALID_REQUEST", Message: "request must contain one JSON object", Status: http.StatusBadRequest})
			return
		}
		card, err := services.Verify(request)
		if err != nil {
			var apiError types.APIError
			if errors.As(err, &apiError) {
				writeError(w, apiError)
			} else {
				writeError(w, types.APIError{Code: "INVALID_REQUEST", Message: err.Error(), Status: http.StatusUnprocessableEntity})
			}
			return
		}
		if err := store.SaveScorecard(r.Context(), request.TenantID, card); err != nil {
			writeError(w, types.APIError{Code: "UPSTREAM_UNAVAILABLE", Message: "scorecard persistence failed: " + err.Error(), Status: http.StatusServiceUnavailable})
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(card)
	}
}

func writeError(w http.ResponseWriter, err types.APIError) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(err.Status)
	_ = json.NewEncoder(w).Encode(err)
}
