package grpcserver

import (
	"context"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/specgate/specgate/services/identity-tenant/internal/jwt"
	"github.com/specgate/specgate/services/identity-tenant/internal/repo"
	identityv1 "github.com/specgate/specgate/shared/go/gen/identity/v1"
)

const defaultTokenTTL = 15 * time.Minute

type service struct {
	identityv1.UnimplementedIdentityServiceServer
	repo     repo.Repository
	signer   *jwt.Signer
	tokenTTL time.Duration
}

// NewServer constructs the IdentityService gRPC server with standard health checks.
func NewServer(repository repo.Repository, signer *jwt.Signer, tokenTTL time.Duration) *grpc.Server {
	if tokenTTL <= 0 {
		tokenTTL = defaultTokenTTL
	}
	srv := grpc.NewServer()
	identityv1.RegisterIdentityServiceServer(srv, &service{
		repo:     repository,
		signer:   signer,
		tokenTTL: tokenTTL,
	})

	healthSrv := health.NewServer()
	healthSrv.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	healthSrv.SetServingStatus(identityv1.IdentityService_ServiceDesc.ServiceName, healthpb.HealthCheckResponse_SERVING)
	healthpb.RegisterHealthServer(srv, healthSrv)

	return srv
}

func (s *service) ValidateKey(ctx context.Context, req *identityv1.ValidateKeyRequest) (*identityv1.ValidateKeyResponse, error) {
	if req == nil || strings.TrimSpace(req.GetApiKey()) == "" {
		return nil, status.Error(codes.InvalidArgument, "api_key is required")
	}

	tenant, valid, err := s.repo.ValidateAPIKey(ctx, req.GetApiKey())
	if err != nil {
		return nil, status.Error(codes.Unavailable, "identity store unavailable")
	}
	return &identityv1.ValidateKeyResponse{
		Valid:  valid,
		Tenant: tenant,
	}, nil
}

func (s *service) IssueToken(ctx context.Context, req *identityv1.IssueTokenRequest) (*identityv1.IssueTokenResponse, error) {
	if req == nil || strings.TrimSpace(req.GetApiKey()) == "" {
		return nil, status.Error(codes.InvalidArgument, "api_key is required")
	}

	tenant, valid, err := s.repo.ValidateAPIKey(ctx, req.GetApiKey())
	if err != nil {
		return nil, status.Error(codes.Unavailable, "identity store unavailable")
	}
	if !valid {
		return nil, status.Error(codes.Unauthenticated, "invalid or revoked api_key")
	}

	token, expiresAt, err := s.signer.Issue(tenant, s.tokenTTL)
	if err != nil {
		return nil, status.Error(codes.Internal, "failed to sign access token")
	}
	return &identityv1.IssueTokenResponse{
		AccessToken: token,
		ExpiresAt:   timestamppb.New(expiresAt),
	}, nil
}

func (s *service) GetQuota(ctx context.Context, req *identityv1.GetQuotaRequest) (*identityv1.GetQuotaResponse, error) {
	if req == nil || strings.TrimSpace(req.GetTenantId()) == "" {
		return nil, status.Error(codes.InvalidArgument, "tenant_id is required")
	}

	quota, err := s.repo.GetQuota(ctx, req.GetTenantId())
	if err != nil {
		return nil, status.Error(codes.Unavailable, "quota lookup failed")
	}
	return &identityv1.GetQuotaResponse{
		MaxRequestsPerMin:   quota.MaxRequestsPerMin,
		MaxRepos:            quota.MaxRepos,
		MaxEmbeddingJobsDay: quota.MaxEmbeddingJobsDay,
	}, nil
}

func (s *service) GetJWKS(_ context.Context, _ *identityv1.GetJWKSRequest) (*identityv1.GetJWKSResponse, error) {
	raw, err := s.signer.JWKSJSON()
	if err != nil {
		return nil, status.Error(codes.Internal, "failed to serialize jwks")
	}
	return &identityv1.GetJWKSResponse{JwksJson: raw}, nil
}
