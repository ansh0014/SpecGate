package tests

import (
	"context"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	grpcserver "github.com/specgate/specgate/services/identity-tenant/internal/grpc"
	"github.com/specgate/specgate/services/identity-tenant/internal/jwt"
	"github.com/specgate/specgate/services/identity-tenant/internal/repo"
	commonv1 "github.com/specgate/specgate/shared/go/gen/common/v1"
	identityv1 "github.com/specgate/specgate/shared/go/gen/identity/v1"
)

const bufConnSize = 1 << 20

type mockRepo struct {
	keys   map[string]*commonv1.TenantContext
	quotas map[string]repo.Quota
}

func (m *mockRepo) ValidateAPIKey(_ context.Context, rawKey string) (*commonv1.TenantContext, bool, error) {
	tenant, ok := m.keys[rawKey]
	return tenant, ok, nil
}

func (m *mockRepo) GetQuota(_ context.Context, tenantID string) (repo.Quota, error) {
	if q, ok := m.quotas[tenantID]; ok {
		return q, nil
	}
	return repo.Quota{MaxRequestsPerMin: 120, MaxRepos: 100, MaxEmbeddingJobsDay: 1000}, nil
}

func (m *mockRepo) Health(_ context.Context) error { return nil }
func (m *mockRepo) Close() error                   { return nil }

func TestIdentityServiceIssueVerifyQuotaAndJWKS(t *testing.T) {
	signer, err := jwt.NewSigner("")
	if err != nil {
		t.Fatal(err)
	}
	mock := &mockRepo{
		keys: map[string]*commonv1.TenantContext{
			"sg_live_testkey": {
				TenantId: "tenant-123",
				OrgId:    "org-1",
				Actor:    "apikey:sg_live",
				Scopes:   []string{"read", "verify"},
			},
		},
		quotas: map[string]repo.Quota{
			"tenant-123": {MaxRequestsPerMin: 240, MaxRepos: 50, MaxEmbeddingJobsDay: 500},
		},
	}

	lis := bufconn.Listen(bufConnSize)
	srv := grpcserver.NewServer(mock, signer, 10*time.Minute)
	go func() { _ = srv.Serve(lis) }()
	defer func() {
		srv.GracefulStop()
		_ = lis.Close()
	}()

	conn, err := grpc.NewClient(
		"passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return lis.DialContext(ctx)
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()

	client := identityv1.NewIdentityServiceClient(conn)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. ValidateKey
	valResp, err := client.ValidateKey(ctx, &identityv1.ValidateKeyRequest{ApiKey: "sg_live_testkey"})
	if err != nil || !valResp.GetValid() || valResp.GetTenant().GetTenantId() != "tenant-123" {
		t.Fatalf("unexpected ValidateKey response: %+v err=%v", valResp, err)
	}

	// 2. IssueToken + verify via JWKS public key
	tokResp, err := client.IssueToken(ctx, &identityv1.IssueTokenRequest{ApiKey: "sg_live_testkey"})
	if err != nil || tokResp.GetAccessToken() == "" {
		t.Fatalf("IssueToken failed: %+v err=%v", tokResp, err)
	}

	jwksResp, err := client.GetJWKS(ctx, &identityv1.GetJWKSRequest{})
	if err != nil {
		t.Fatalf("GetJWKS failed: %v", err)
	}
	pubKeys, err := jwt.ParseEd25519JWKS(jwksResp.GetJwksJson())
	if err != nil || len(pubKeys) != 1 {
		t.Fatalf("ParseEd25519JWKS failed: %v", err)
	}
	for _, pub := range pubKeys {
		verified, err := jwt.VerifyWithPublicKey(tokResp.GetAccessToken(), pub, time.Now().UTC())
		if err != nil || verified.GetTenantId() != "tenant-123" {
			t.Fatalf("JWT verification failed: %+v err=%v", verified, err)
		}
	}

	// 3. Invalid key rejected with Unauthenticated
	_, err = client.IssueToken(ctx, &identityv1.IssueTokenRequest{ApiKey: "bad-key"})
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("expected Unauthenticated, got %v", err)
	}

	// 4. GetQuota
	qResp, err := client.GetQuota(ctx, &identityv1.GetQuotaRequest{TenantId: "tenant-123"})
	if err != nil || qResp.GetMaxRequestsPerMin() != 240 {
		t.Fatalf("unexpected quota: %+v err=%v", qResp, err)
	}
}
