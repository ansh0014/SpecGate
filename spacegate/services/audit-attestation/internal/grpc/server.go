package grpcserver

import (
	"context"
	"errors"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"

	"github.com/specgate/specgate/services/audit-attestation/internal/repo"
	"github.com/specgate/specgate/services/audit-attestation/internal/signer"
	auditv1 "github.com/specgate/specgate/shared/go/gen/audit/v1"
	commonv1 "github.com/specgate/specgate/shared/go/gen/common/v1"
)

type service struct {
	auditv1.UnimplementedAuditServiceServer
	repo   repo.Repository
	signer *signer.Ed25519Signer
}

func NewServer(repository repo.Repository, sig *signer.Ed25519Signer) *grpc.Server {
	srv := grpc.NewServer()
	auditv1.RegisterAuditServiceServer(srv, &service{repo: repository, signer: sig})

	healthSrv := health.NewServer()
	healthSrv.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	healthSrv.SetServingStatus(auditv1.AuditService_ServiceDesc.ServiceName, healthpb.HealthCheckResponse_SERVING)
	healthpb.RegisterHealthServer(srv, healthSrv)

	return srv
}

func (s *service) SignAttestation(
	ctx context.Context,
	req *auditv1.SignAttestationRequest,
) (*auditv1.SignAttestationResponse, error) {
	if req == nil || req.GetTenant().GetTenantId() == "" || req.GetScorecard() == nil {
		return nil, status.Error(codes.InvalidArgument, "tenant and scorecard are required")
	}
	card := req.GetScorecard()
	if card.GetRepositoryId() == "" || card.GetHeadSha() == "" || card.GetDiffHash() == "" {
		return nil, status.Error(codes.InvalidArgument, "scorecard repository_id, head_sha, and diff_hash are required")
	}

	verdict := strings.TrimPrefix(card.GetVerdict().String(), "VERDICT_")
	if card.GetVerdict() == commonv1.Verdict_VERDICT_UNSPECIFIED {
		return nil, status.Error(codes.InvalidArgument, "scorecard verdict is required")
	}

	stmtJSON, sigB64, err := s.signer.Sign(signer.Statement{
		TenantID:       req.GetTenant().GetTenantId(),
		RepositoryID:   card.GetRepositoryId(),
		BaseSHA:        card.GetBaseSha(),
		HeadSHA:        card.GetHeadSha(),
		PolicyTreeHash: card.GetPolicyTreeHash(),
		ContractHash:   card.GetContractHash(),
		DiffHash:       card.GetDiffHash(),
		Verdict:        verdict,
		EvidenceHash:   req.GetEvidenceHash(),
	})
	if err != nil {
		return nil, status.Error(codes.Internal, "failed to sign attestation statement")
	}

	actor := req.GetTenant().GetActor()
	if actor == "" {
		actor = req.GetTenant().GetTenantId()
	}

	att, err := s.repo.SaveAttestation(ctx, repo.SaveAttestationInput{
		TenantID:       req.GetTenant().GetTenantId(),
		RepositoryID:   card.GetRepositoryId(),
		Actor:          actor,
		BaseSHA:        card.GetBaseSha(),
		HeadSHA:        card.GetHeadSha(),
		PolicyTreeHash: card.GetPolicyTreeHash(),
		ContractHash:   card.GetContractHash(),
		DiffHash:       card.GetDiffHash(),
		Verdict:        verdict,
		SigningKeyID:   s.signer.KeyID(),
		SignatureB64:   sigB64,
		StatementJSON:  stmtJSON,
	})
	if err != nil {
		return nil, status.Error(codes.Unavailable, err.Error())
	}
	return &auditv1.SignAttestationResponse{Attestation: att}, nil
}

func (s *service) VerifyAttestation(
	ctx context.Context,
	req *auditv1.VerifyAttestationRequest,
) (*auditv1.VerifyAttestationResponse, error) {
	if req == nil || req.GetTenant().GetTenantId() == "" || req.GetRepositoryId() == "" || req.GetHeadSha() == "" {
		return nil, status.Error(codes.InvalidArgument, "tenant, repository_id, and head_sha are required")
	}

	att, err := s.repo.LatestAttestation(ctx, req.GetTenant().GetTenantId(), req.GetRepositoryId(), req.GetHeadSha())
	if errors.Is(err, repo.ErrNotFound) {
		return &auditv1.VerifyAttestationResponse{Valid: false}, nil
	}
	if err != nil {
		return nil, status.Error(codes.Unavailable, err.Error())
	}

	valid := s.signer.Verify(att.GetStatementJson(), att.GetSignatureB64())
	return &auditv1.VerifyAttestationResponse{
		Valid:       valid,
		Attestation: att,
	}, nil
}

func (s *service) ListAuditTrail(
	ctx context.Context,
	req *auditv1.ListAuditTrailRequest,
) (*auditv1.ListAuditTrailResponse, error) {
	if req == nil || req.GetTenant().GetTenantId() == "" {
		return nil, status.Error(codes.InvalidArgument, "tenant.tenant_id is required")
	}

	entries, err := s.repo.ListAuditTrail(ctx, req.GetTenant().GetTenantId(), req.GetRepositoryId(), int(req.GetLimit()))
	if err != nil {
		return nil, status.Error(codes.Unavailable, err.Error())
	}
	return &auditv1.ListAuditTrailResponse{Entries: entries}, nil
}
