package grpcserver

import (
	"context"
	"errors"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"

	"github.com/specgate/specgate/services/spec-graph/internal/repo"
	graphv1 "github.com/specgate/specgate/shared/go/gen/graph/v1"
)

type service struct {
	graphv1.UnimplementedSpecGraphServiceServer
	repo repo.Repository
}

// NewServer constructs the SpecGraphService gRPC server with standard health checks.
func NewServer(repository repo.Repository) *grpc.Server {
	srv := grpc.NewServer()
	graphv1.RegisterSpecGraphServiceServer(srv, &service{repo: repository})

	healthSrv := health.NewServer()
	healthSrv.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	healthSrv.SetServingStatus(graphv1.SpecGraphService_ServiceDesc.ServiceName, healthpb.HealthCheckResponse_SERVING)
	healthpb.RegisterHealthServer(srv, healthSrv)

	return srv
}

func (s *service) ResolveEffectivePolicy(
	ctx context.Context,
	req *graphv1.ResolveEffectivePolicyRequest,
) (*graphv1.ResolveEffectivePolicyResponse, error) {
	if req == nil || req.GetTenant().GetTenantId() == "" || strings.TrimSpace(req.GetRepositoryId()) == "" {
		return nil, status.Error(codes.InvalidArgument, "tenant.tenant_id and repository_id are required")
	}

	effective, err := s.repo.ResolveEffectivePolicy(ctx, req.GetTenant().GetTenantId(), req.GetRepositoryId(), req.GetScope())
	if err != nil {
		return nil, mapRepoError(err)
	}

	return &graphv1.ResolveEffectivePolicyResponse{
		PolicyRevision:   effective.PolicyRevision,
		PolicyTreeHash:   effective.PolicyTreeHash,
		Guardrails:       effective.Guardrails,
		ActiveExceptions: effective.ActiveExceptions,
	}, nil
}

func (s *service) UpsertNode(ctx context.Context, req *graphv1.UpsertNodeRequest) (*graphv1.UpsertNodeResponse, error) {
	if req == nil || req.GetTenant().GetTenantId() == "" || strings.TrimSpace(req.GetRepositoryId()) == "" || strings.TrimSpace(req.GetRef()) == "" {
		return nil, status.Error(codes.InvalidArgument, "tenant.tenant_id, repository_id, and ref are required")
	}
	nodeType := fromProtoNodeType(req.GetNodeType())
	if nodeType == "" {
		return nil, status.Error(codes.InvalidArgument, "valid node_type is required")
	}

	var expiresAt *time.Time
	if req.GetExpiresAt() != nil {
		t := req.GetExpiresAt().AsTime().UTC()
		expiresAt = &t
	}

	nodeID, rev, err := s.repo.UpsertNode(ctx, repo.UpsertNodeInput{
		TenantID:         req.GetTenant().GetTenantId(),
		RepositoryID:     req.GetRepositoryId(),
		NodeID:           req.GetNodeId(),
		NodeType:         nodeType,
		Ref:              req.GetRef(),
		ExpectedRevision: req.GetExpectedRevision(),
		PayloadJSON:      req.GetPayloadJson(),
		ExpiresAt:        expiresAt,
	})
	if err != nil {
		return nil, mapRepoError(err)
	}

	return &graphv1.UpsertNodeResponse{NodeId: nodeID, Revision: rev}, nil
}

func (s *service) UpsertEdge(ctx context.Context, req *graphv1.UpsertEdgeRequest) (*graphv1.UpsertEdgeResponse, error) {
	if req == nil || req.GetTenant().GetTenantId() == "" || req.GetFromNodeId() == "" || req.GetToNodeId() == "" {
		return nil, status.Error(codes.InvalidArgument, "tenant.tenant_id, from_node_id, and to_node_id are required")
	}
	edgeType := fromProtoEdgeType(req.GetEdgeType())
	if edgeType == "" {
		return nil, status.Error(codes.InvalidArgument, "valid edge_type is required")
	}

	edgeID, err := s.repo.UpsertEdge(ctx, repo.UpsertEdgeInput{
		TenantID:   req.GetTenant().GetTenantId(),
		FromNodeID: req.GetFromNodeId(),
		ToNodeID:   req.GetToNodeId(),
		EdgeType:   edgeType,
	})
	if err != nil {
		return nil, mapRepoError(err)
	}

	return &graphv1.UpsertEdgeResponse{EdgeId: edgeID}, nil
}

func (s *service) ApproveException(
	ctx context.Context,
	req *graphv1.ApproveExceptionRequest,
) (*graphv1.ApproveExceptionResponse, error) {
	if req == nil || req.GetTenant().GetTenantId() == "" || req.GetRepositoryId() == "" || req.GetRuleId() == "" || req.GetExpiresAt() == nil {
		return nil, status.Error(codes.InvalidArgument, "tenant, repository_id, rule_id, and expires_at are required")
	}
	expiresAt := req.GetExpiresAt().AsTime().UTC()
	if !expiresAt.After(time.Now().UTC()) {
		return nil, status.Error(codes.InvalidArgument, "expires_at must be in the future")
	}

	approvedBy := req.GetTenant().GetActor()
	if approvedBy == "" {
		approvedBy = req.GetTenant().GetTenantId()
	}

	exc, err := s.repo.ApproveException(ctx, repo.ApproveExceptionInput{
		TenantID:     req.GetTenant().GetTenantId(),
		RepositoryID: req.GetRepositoryId(),
		RuleID:       req.GetRuleId(),
		PathGlob:     req.GetPathGlob(),
		Reason:       req.GetReason(),
		ApprovedBy:   approvedBy,
		ExpiresAt:    expiresAt,
	})
	if err != nil {
		return nil, mapRepoError(err)
	}
	return &graphv1.ApproveExceptionResponse{Exception: exc}, nil
}

func mapRepoError(err error) error {
	switch {
	case errors.Is(err, repo.ErrRevisionConflict):
		return status.Error(codes.Aborted, err.Error())
	case errors.Is(err, repo.ErrCycleDetected):
		return status.Error(codes.FailedPrecondition, err.Error())
	default:
		return status.Error(codes.Unavailable, err.Error())
	}
}

func fromProtoNodeType(t graphv1.NodeType) string {
	switch t {
	case graphv1.NodeType_NODE_TYPE_ADR:
		return "ADR"
	case graphv1.NodeType_NODE_TYPE_RULE:
		return "RULE"
	case graphv1.NodeType_NODE_TYPE_MODULE:
		return "MODULE"
	case graphv1.NodeType_NODE_TYPE_LESSON:
		return "LESSON"
	case graphv1.NodeType_NODE_TYPE_EXCEPTION:
		return "EXCEPTION"
	default:
		return ""
	}
}

func fromProtoEdgeType(t graphv1.EdgeType) string {
	switch t {
	case graphv1.EdgeType_EDGE_TYPE_SUPERSEDES:
		return "SUPERSEDES"
	case graphv1.EdgeType_EDGE_TYPE_APPLIES_TO:
		return "APPLIES_TO"
	case graphv1.EdgeType_EDGE_TYPE_BLOCKS:
		return "BLOCKS"
	case graphv1.EdgeType_EDGE_TYPE_DEPENDS_ON:
		return "DEPENDS_ON"
	default:
		return ""
	}
}
