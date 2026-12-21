package routes

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/specgate/specgate/services/api-gateway/internal/config"
)

func TestRoutesHealthAndMemoryForwarding(t *testing.T) {
	compilerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"path":"` + r.URL.Path + `"}`))
	}))
	defer compilerSrv.Close()

	verifierSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"path":"` + r.URL.Path + `"}`))
	}))
	defer verifierSrv.Close()

	const secret = "route-secret"
	router := NewRouter(config.Config{
		Port:        "8080",
		HMACSecret:  secret,
		CompilerURL: compilerSrv.URL,
		VerifierURL: verifierSrv.URL,
	})

	// Health does not require HMAC
	healthRec := httptest.NewRecorder()
	router.ServeHTTP(healthRec, httptest.NewRequest(http.MethodGet, "/health", nil))
	if healthRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /health, got %d", healthRec.Code)
	}

	// Signed POST to /api/v1/memory/search forwards to compiler /v1/memory/search
	body := []byte(`{"tenantId":"t1","query":"grpc"}`)
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(ts + "."))
	_, _ = mac.Write(body)
	sig := hex.EncodeToString(mac.Sum(nil))

	req := httptest.NewRequest(http.MethodPost, "/api/v1/memory/search", bytes.NewReader(body))
	req.Header.Set("X-SpecGate-Timestamp", ts)
	req.Header.Set("X-SpecGate-Signature", sig)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("/v1/memory/search")) {
		t.Fatalf("expected forwarded /v1/memory/search, got %d %s", rec.Code, rec.Body.String())
	}
}
