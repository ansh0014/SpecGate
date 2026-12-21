package middleware

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"net/http"
	"strconv"
	"time"
)

func VerifyHMAC(secret string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/health" {
			next.ServeHTTP(w, r)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 5<<20)
		body, err := io.ReadAll(r.Body)
		if err != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				writeJSONError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "request body exceeds 5 MiB")
			} else {
				writeJSONError(w, http.StatusBadRequest, "INVALID_REQUEST", "unable to read request body")
			}
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))

		ts := r.Header.Get("X-SpecGate-Timestamp")
		unix, err := strconv.ParseInt(ts, 10, 64)
		now := time.Now().Unix()
		if err != nil || unix < 0 || !withinWindow(now, unix, 300) {
			writeJSONError(w, http.StatusUnauthorized, "UNAUTHORIZED", "invalid or expired timestamp")
			return
		}

		provided, err := hex.DecodeString(r.Header.Get("X-SpecGate-Signature"))
		if err != nil || len(provided) == 0 {
			writeJSONError(w, http.StatusUnauthorized, "UNAUTHORIZED", "invalid signature")
			return
		}

		mac := hmac.New(sha256.New, []byte(secret))
		_, _ = mac.Write([]byte(ts + "."))
		_, _ = mac.Write(body)
		if !hmac.Equal(provided, mac.Sum(nil)) {
			writeJSONError(w, http.StatusUnauthorized, "UNAUTHORIZED", "invalid signature")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func withinWindow(now, ts, maxSkew int64) bool {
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
	_, _ = w.Write([]byte(`{"code":"` + code + `","message":"` + message + `"}`))
}
