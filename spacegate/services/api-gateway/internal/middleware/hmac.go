package middleware

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/specgate/specgate/shared/go/types"
)

const (
	maxRequestBodyBytes = 5 << 20
	maxTimestampSkewSec = 300
)

func VerifyHMAC(secret string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/health" {
			next.ServeHTTP(w, r)
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
		body, err := io.ReadAll(r.Body)
		if err != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				writeJSONError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "request body exceeds 5 MiB")
				return
			}
			writeJSONError(w, http.StatusBadRequest, "INVALID_REQUEST", "unable to read request body")
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))

		timestampHeader := r.Header.Get("X-SpecGate-Timestamp")
		unixTimestamp, err := strconv.ParseInt(timestampHeader, 10, 64)
		if err != nil || unixTimestamp < 0 || !isWithinWindow(time.Now().Unix(), unixTimestamp, maxTimestampSkewSec) {
			writeJSONError(w, http.StatusUnauthorized, "UNAUTHORIZED", "invalid or expired timestamp")
			return
		}

		providedSignature, err := hex.DecodeString(r.Header.Get("X-SpecGate-Signature"))
		if err != nil || len(providedSignature) == 0 {
			writeJSONError(w, http.StatusUnauthorized, "UNAUTHORIZED", "invalid signature")
			return
		}

		mac := hmac.New(sha256.New, []byte(secret))
		_, _ = mac.Write([]byte(timestampHeader + "."))
		_, _ = mac.Write(body)
		if !hmac.Equal(providedSignature, mac.Sum(nil)) {
			writeJSONError(w, http.StatusUnauthorized, "UNAUTHORIZED", "invalid signature")
			return
		}

		next.ServeHTTP(w, r)
	})
}

func isWithinWindow(now, ts, maxSkew int64) bool {
	if now >= ts {
		return now-ts <= maxSkew
	}
	if ts-now == math.MinInt64 {
		return false
	}
	return ts-now <= maxSkew
}

func writeJSONError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(types.APIError{Code: code, Message: message, Status: status}); err != nil {
		log.Printf("middleware error write failed: %v", err)
	}
}
