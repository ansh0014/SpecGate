package middleware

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

	commonv1 "github.com/specgate/specgate/shared/go/gen/common/v1"
)

func sign(secret, ts string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(ts + "."))
	_, _ = mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

func TestVerifyHMACAllowsValidSignatureAndRejectsInvalid(t *testing.T) {
	const secret = "test-secret"
	h := VerifyHMAC(secret, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	body := []byte(`{"issueKey":"SG-1"}`)
	ts := strconv.FormatInt(time.Now().Unix(), 10)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/compile", bytes.NewReader(body))
	req.Header.Set("X-SpecGate-Timestamp", ts)
	req.Header.Set("X-SpecGate-Signature", sign(secret, ts, body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid signature, got %d", rec.Code)
	}

	bad := httptest.NewRequest(http.MethodPost, "/api/v1/compile", bytes.NewReader(body))
	bad.Header.Set("X-SpecGate-Timestamp", ts)
	bad.Header.Set("X-SpecGate-Signature", "deadbeef")
	badRec := httptest.NewRecorder()
	h.ServeHTTP(badRec, bad)
	if badRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bad signature, got %d", badRec.Code)
	}
}

func TestRateLimitSeparatesTenantsBehindProxy(t *testing.T) {
	h := RateLimit(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	for i := 0; i < 120; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/verify", nil)
		req.RemoteAddr = "10.0.0.2:12345"
		req = req.WithContext(WithTenant(req.Context(), &commonv1.TenantContext{TenantId: "tenant-a"}))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("request %d unexpectedly blocked: %d", i, rec.Code)
		}
	}

	// 121st request for tenant-a is rate limited
	blocked := httptest.NewRequest(http.MethodPost, "/api/v1/verify", nil)
	blocked.RemoteAddr = "10.0.0.2:12345"
	blocked = blocked.WithContext(WithTenant(blocked.Context(), &commonv1.TenantContext{TenantId: "tenant-a"}))
	blockedRec := httptest.NewRecorder()
	h.ServeHTTP(blockedRec, blocked)
	if blockedRec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 for tenant-a, got %d", blockedRec.Code)
	}

	// tenant-b behind the same proxy IP is still allowed
	other := httptest.NewRequest(http.MethodPost, "/api/v1/verify", nil)
	other.RemoteAddr = "10.0.0.2:12345"
	other = other.WithContext(WithTenant(other.Context(), &commonv1.TenantContext{TenantId: "tenant-b"}))
	otherRec := httptest.NewRecorder()
	h.ServeHTTP(otherRec, other)
	if otherRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for tenant-b, got %d", otherRec.Code)
	}
}
