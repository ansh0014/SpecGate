package routes

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/specgate/specgate/services/api-gateway/internal/clients"
	"github.com/specgate/specgate/services/api-gateway/internal/config"
	commonv1 "github.com/specgate/specgate/shared/go/gen/common/v1"
	identityv1 "github.com/specgate/specgate/shared/go/gen/identity/v1"
	verifierv1 "github.com/specgate/specgate/shared/go/gen/verifier/v1"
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

type stubIdentityClient struct {
	identityv1.IdentityServiceClient
	priv ed25519.PrivateKey
	pub  ed25519.PublicKey
	kid  string
}

func (s *stubIdentityClient) IssueToken(_ context.Context, req *identityv1.IssueTokenRequest, _ ...grpc.CallOption) (*identityv1.IssueTokenResponse, error) {
	exp := time.Now().UTC().Add(10 * time.Minute)
	hdr, _ := json.Marshal(map[string]string{"alg": "EdDSA", "typ": "JWT", "kid": s.kid})
	claims, _ := json.Marshal(map[string]any{
		"sub": "apikey:sg_test",
		"tid": "tenant-verified",
		"oid": "org-1",
		"scp": []string{"verify"},
		"exp": exp.Unix(),
	})
	input := base64.RawURLEncoding.EncodeToString(hdr) + "." + base64.RawURLEncoding.EncodeToString(claims)
	sig := ed25519.Sign(s.priv, []byte(input))
	return &identityv1.IssueTokenResponse{
		AccessToken: input + "." + base64.RawURLEncoding.EncodeToString(sig),
		ExpiresAt:   timestamppb.New(exp),
	}, nil
}

func (s *stubIdentityClient) GetJWKS(_ context.Context, _ *identityv1.GetJWKSRequest, _ ...grpc.CallOption) (*identityv1.GetJWKSResponse, error) {
	raw, _ := json.Marshal(map[string]any{
		"keys": []map[string]string{{
			"kty": "OKP", "crv": "Ed25519", "alg": "EdDSA", "use": "sig", "kid": s.kid,
			"x": base64.RawURLEncoding.EncodeToString(s.pub),
		}},
	})
	return &identityv1.GetJWKSResponse{JwksJson: raw}, nil
}

type stubVerifierClient struct {
	verifierv1.VerifierServiceClient
	seenTenantID string
}

func (s *stubVerifierClient) VerifyDiff(_ context.Context, req *verifierv1.VerifyDiffRequest, _ ...grpc.CallOption) (*verifierv1.VerifyDiffResponse, error) {
	s.seenTenantID = req.GetTenant().GetTenantId()
	return &verifierv1.VerifyDiffResponse{
		Scorecard: &commonv1.Scorecard{
			TenantId:     s.seenTenantID,
			RepositoryId: req.GetContract().GetRepositoryId(),
			Verdict:      commonv1.Verdict_VERDICT_PASS,
			Mode:         commonv1.VerificationMode_VERIFICATION_MODE_AUTHORITATIVE,
			VerifiedAt:   timestamppb.New(time.Now().UTC()),
		},
	}, nil
}

func TestGatewayAuthTokenAndVerifyOverGRPC(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	idClient := &stubIdentityClient{priv: priv, pub: pub, kid: "k1"}
	verClient := &stubVerifierClient{}

	router := NewRouterWithClients(config.Config{Port: "8080"}, &clients.GRPCClients{
		Identity: idClient,
		Verifier: verClient,
	})

	// 1. Unauthenticated verify request is rejected with 401
	unauthRec := httptest.NewRecorder()
	router.ServeHTTP(unauthRec, httptest.NewRequest(http.MethodPost, "/api/v1/verify", strings.NewReader(`{}`)))
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without auth, got %d", unauthRec.Code)
	}

	// 2. Exchange API key for Ed25519 JWT
	tokReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/token", strings.NewReader(`{"apiKey":"sg_live_ok"}`))
	tokRec := httptest.NewRecorder()
	router.ServeHTTP(tokRec, tokReq)
	if tokRec.Code != http.StatusOK {
		t.Fatalf("expected 200 from /api/v1/auth/token, got %d %s", tokRec.Code, tokRec.Body.String())
	}
	var tokBody struct {
		AccessToken string `json:"accessToken"`
	}
	if err := json.Unmarshal(tokRec.Body.Bytes(), &tokBody); err != nil || tokBody.AccessToken == "" {
		t.Fatalf("invalid token response: %s", tokRec.Body.String())
	}

	// 3. Verify over gRPC with spoofed tenantId in body -> overwritten by verified JWT tenantId
	verifyPayload := `{
		"tenantId": "spoofed-evil-tenant",
		"baseSha": "abc",
		"headSha": "def",
		"unifiedDiff": "diff --git a/a.go b/a.go\n+++ b/a.go\n@@ -0,0 +1 @@\n+package a\n",
		"contract": {
			"tenantId": "spoofed-evil-tenant",
			"repositoryId": "repo-1",
			"policyRevision": 1,
			"policyTreeHash": "` + strings.Repeat("a", 40) + `",
			"contractHash": "` + strings.Repeat("b", 64) + `",
			"sourceFingerprint": "` + strings.Repeat("c", 64) + `",
			"status": "READY",
			"compiledAt": "` + time.Now().UTC().Format(time.RFC3339) + `"
		}
	}`
	verReq := httptest.NewRequest(http.MethodPost, "/api/v1/verify", strings.NewReader(verifyPayload))
	verReq.Header.Set("Authorization", "Bearer "+tokBody.AccessToken)
	verRec := httptest.NewRecorder()
	router.ServeHTTP(verRec, verReq)
	if verRec.Code != http.StatusOK {
		t.Fatalf("expected 200 from gRPC /api/v1/verify, got %d %s", verRec.Code, verRec.Body.String())
	}
	if verClient.seenTenantID != "tenant-verified" {
		t.Fatalf("expected verified tenantId 'tenant-verified', got %q", verClient.seenTenantID)
	}
}
