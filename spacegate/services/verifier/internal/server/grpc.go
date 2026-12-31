package server

import (
	"bytes"
	"context"
	"errors"
	"io"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/specgate/specgate/services/verifier/internal/store"
	"github.com/specgate/specgate/services/verifier/internal/verifier"
	commonv1 "github.com/specgate/specgate/shared/go/gen/common/v1"
	verifierv1 "github.com/specgate/specgate/shared/go/gen/verifier/v1"
	"github.com/specgate/specgate/shared/go/types"
)

const (
	maxStreamDiffBytes = 16 << 20
	maxStreamASTFiles  = 500
)

type grpcService struct {
	verifierv1.UnimplementedVerifierServiceServer
	pool  *verifier.Pool
	store *store.Store
}

// NewGRPCServer constructs the Verifier gRPC server with standard health checks registered.
func NewGRPCServer(pool *verifier.Pool, dbStore *store.Store) *grpc.Server {
	srv := grpc.NewServer()
	verifierv1.RegisterVerifierServiceServer(srv, &grpcService{
		pool:  pool,
		store: dbStore,
	})

	healthSrv := health.NewServer()
	healthSrv.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	healthSrv.SetServingStatus(verifierv1.VerifierService_ServiceDesc.ServiceName, healthpb.HealthCheckResponse_SERVING)
	healthpb.RegisterHealthServer(srv, healthSrv)

	return srv
}

func (s *grpcService) VerifyDiff(ctx context.Context, req *verifierv1.VerifyDiffRequest) (*verifierv1.VerifyDiffResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}
	domainReq := fromProtoVerifyRequest(req, string(req.GetUnifiedDiff()), fromProtoSourceFiles(req.GetAstFiles()))
	card, err := s.executeVerify(ctx, domainReq)
	if err != nil {
		return nil, toGRPCError(err)
	}
	return &verifierv1.VerifyDiffResponse{Scorecard: toProtoScorecard(card)}, nil
}

func (s *grpcService) VerifyStream(stream verifierv1.VerifierService_VerifyStreamServer) error {
	var (
		meta    *verifierv1.VerifyDiffRequest
		diffBuf bytes.Buffer
		files   = make(map[string]string)
	)

	for {
		chunk, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}

		switch part := chunk.GetPart().(type) {
		case *verifierv1.VerifyStreamChunk_Metadata:
			meta = part.Metadata
		case *verifierv1.VerifyStreamChunk_DiffChunk:
			if diffBuf.Len()+len(part.DiffChunk) > maxStreamDiffBytes {
				return status.Error(codes.ResourceExhausted, "streamed diff exceeds 16 MiB limit")
			}
			diffBuf.Write(part.DiffChunk)
		case *verifierv1.VerifyStreamChunk_AstFile:
			if len(files) >= maxStreamASTFiles {
				return status.Error(codes.ResourceExhausted, "too many AST source files in stream")
			}
			if part.AstFile != nil && part.AstFile.GetPath() != "" {
				files[part.AstFile.GetPath()] = string(part.AstFile.GetContent())
			}
		}
	}

	if meta == nil {
		return status.Error(codes.InvalidArgument, "stream metadata frame is required")
	}

	diffText := diffBuf.String()
	if diffText == "" {
		diffText = string(meta.GetUnifiedDiff())
	}
	for k, v := range fromProtoSourceFiles(meta.GetAstFiles()) {
		if _, exists := files[k]; !exists {
			files[k] = v
		}
	}

	domainReq := fromProtoVerifyRequest(meta, diffText, files)
	card, err := s.executeVerify(stream.Context(), domainReq)
	if err != nil {
		return toGRPCError(err)
	}
	return stream.SendAndClose(&verifierv1.VerifyDiffResponse{
		Scorecard: toProtoScorecard(card),
	})
}

func (s *grpcService) executeVerify(ctx context.Context, request types.VerifyRequest) (types.Scorecard, error) {
	if request.Mode == "" || request.Mode == "AUTHORITATIVE" {
		if err := s.store.CheckPolicyRevision(ctx, request.TenantID, request.Contract.RepositoryID, request.Contract.PolicyRevision); err != nil {
			return types.Scorecard{}, err
		}
	}

	card, err := s.pool.Submit(ctx, request)
	if err != nil {
		return types.Scorecard{}, err
	}
	if err := s.store.SaveScorecard(ctx, request.TenantID, card); err != nil {
		return types.Scorecard{}, types.APIError{
			Code:    "UPSTREAM_UNAVAILABLE",
			Message: "scorecard persistence failed",
		}
	}
	return card, nil
}

func toGRPCError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return status.Error(codes.DeadlineExceeded, err.Error())
	}
	if errors.Is(err, context.Canceled) {
		return status.Error(codes.Canceled, err.Error())
	}

	var apiErr types.APIError
	if !errors.As(err, &apiErr) {
		return status.Error(codes.Internal, err.Error())
	}

	switch apiErr.Code {
	case "INVALID_REQUEST":
		return status.Error(codes.InvalidArgument, apiErr.Message)
	case "CONTRACT_NOT_READY", "CONTRACT_STALE":
		return status.Error(codes.FailedPrecondition, apiErr.Message)
	case "RESOURCE_EXHAUSTED", "PAYLOAD_TOO_LARGE":
		return status.Error(codes.ResourceExhausted, apiErr.Message)
	case "UPSTREAM_UNAVAILABLE":
		return status.Error(codes.Unavailable, apiErr.Message)
	default:
		return status.Error(codes.Internal, apiErr.Message)
	}
}

func fromProtoVerifyRequest(req *verifierv1.VerifyDiffRequest, unifiedDiff string, files map[string]string) types.VerifyRequest {
	tenantID := req.GetTenant().GetTenantId()
	contract := fromProtoContract(req.GetContract(), tenantID)
	if tenantID == "" {
		tenantID = contract.TenantID
	}

	evidence := make([]types.ACEvidence, 0, len(req.GetAcEvidence()))
	for _, item := range req.GetAcEvidence() {
		evidence = append(evidence, types.ACEvidence{
			CriterionID: item.GetCriterionId(),
			Evidence:    item.GetEvidence(),
		})
	}

	return types.VerifyRequest{
		TenantID:        tenantID,
		Contract:        contract,
		BaseSHA:         req.GetBaseSha(),
		HeadSHA:         req.GetHeadSha(),
		PRURL:           req.GetPrUrl(),
		Mode:            fromProtoVerifyMode(req.GetMode()),
		VerifierVersion: req.GetVerifierVersion(),
		UnifiedDiff:     unifiedDiff,
		ACEvidence:      evidence,
		Files:           files,
	}
}

func fromProtoSourceFiles(sourceFiles []*verifierv1.SourceFile) map[string]string {
	if len(sourceFiles) == 0 {
		return nil
	}
	files := make(map[string]string, len(sourceFiles))
	for _, item := range sourceFiles {
		if item.GetPath() != "" {
			files[item.GetPath()] = string(item.GetContent())
		}
	}
	return files
}

func fromProtoContract(c *commonv1.ContextContract, fallbackTenant string) types.ContextContract {
	if c == nil {
		return types.ContextContract{TenantID: fallbackTenant}
	}
	tenantID := c.GetTenantId()
	if tenantID == "" {
		tenantID = fallbackTenant
	}

	guardrails := make([]types.GuardrailRule, 0, len(c.GetGuardrails()))
	for _, g := range c.GetGuardrails() {
		guardrails = append(guardrails, types.GuardrailRule{
			ID:         g.GetId(),
			Type:       fromProtoRuleType(g.GetType()),
			Pattern:    g.GetPattern(),
			Severity:   fromProtoSeverity(g.GetSeverity()),
			SourceTier: int(g.GetSourceTier()),
			SourceRef:  g.GetSourceRef(),
			Rationale:  g.GetRationale(),
		})
	}

	exceptions := make([]types.PolicyException, 0, len(c.GetExceptions()))
	for _, e := range c.GetExceptions() {
		expiresAt := ""
		if e.GetExpiresAt() != nil {
			expiresAt = e.GetExpiresAt().AsTime().UTC().Format(time.RFC3339)
		}
		exceptions = append(exceptions, types.PolicyException{
			ID:         e.GetId(),
			RuleID:     e.GetRuleId(),
			PathGlob:   e.GetPathGlob(),
			Reason:     e.GetReason(),
			ApprovedBy: e.GetApprovedBy(),
			ExpiresAt:  expiresAt,
		})
	}

	criteria := make([]types.AcceptanceCriterion, 0, len(c.GetAcceptanceCriteria()))
	for _, ac := range c.GetAcceptanceCriteria() {
		criteria = append(criteria, types.AcceptanceCriterion{
			ID:          ac.GetId(),
			Description: ac.GetDescription(),
			SourceRef:   ac.GetSourceRef(),
		})
	}

	compiledAt := ""
	if c.GetCompiledAt() != nil {
		compiledAt = c.GetCompiledAt().AsTime().UTC().Format(time.RFC3339Nano)
	}

	return types.ContextContract{
		TenantID:           tenantID,
		RepositoryID:       c.GetRepositoryId(),
		Scope:              c.GetScope(),
		PolicyRevision:     c.GetPolicyRevision(),
		PolicyTreeHash:     c.GetPolicyTreeHash(),
		ContractHash:       c.GetContractHash(),
		SourceFingerprint:  c.GetSourceFingerprint(),
		Status:             fromProtoContractStatus(c.GetStatus()),
		Guardrails:         guardrails,
		Exceptions:         exceptions,
		AcceptanceCriteria: criteria,
		AdvisoryDegraded:   c.GetAdvisoryDegraded(),
		CompiledAt:         compiledAt,
	}
}

func toProtoScorecard(card types.Scorecard) *commonv1.Scorecard {
	violations := make([]*commonv1.Violation, 0, len(card.Violations))
	for _, v := range card.Violations {
		violations = append(violations, &commonv1.Violation{
			RuleId:   v.RuleID,
			Severity: toProtoSeverity(v.Severity),
			File:     v.File,
			Line:     uint32(v.Line),
			Message:  v.Message,
		})
	}

	evidence := make([]*commonv1.ACEvidence, 0, len(card.ACEvidence))
	for _, ac := range card.ACEvidence {
		evidence = append(evidence, &commonv1.ACEvidence{
			CriterionId: ac.CriterionID,
			Evidence:    ac.Evidence,
		})
	}

	verifiedAt, err := time.Parse(time.RFC3339Nano, card.VerifiedAt)
	if err != nil {
		verifiedAt = time.Now().UTC()
	}

	return &commonv1.Scorecard{
		TenantId:         card.TenantID,
		RepositoryId:     card.RepositoryID,
		Verdict:          toProtoVerdict(card.Verdict),
		Mode:             toProtoVerifyMode(card.Mode),
		PolicyRevision:   uint64(card.PolicyRevision),
		PolicyTreeHash:   card.PolicyTreeHash,
		PolicyModified:   card.PolicyModified,
		ContractHash:     card.ContractHash,
		BaseSha:          card.BaseSHA,
		HeadSha:          card.HeadSHA,
		PrUrl:            card.PRURL,
		DiffHash:         card.DiffHash,
		Engine:           card.Engine,
		VerifierVersion:  card.VerifierVersion,
		RulesEvaluated:   uint32(card.RulesEvaluated),
		CriticalFailures: uint32(card.CriticalFailures),
		Warnings:         uint32(card.Warnings),
		Violations:       violations,
		AcEvidence:       evidence,
		VerifiedAt:       timestamppb.New(verifiedAt),
	}
}

func fromProtoRuleType(rt commonv1.RuleType) string {
	switch rt {
	case commonv1.RuleType_RULE_TYPE_FORBID_IMPORT:
		return "FORBID_IMPORT"
	case commonv1.RuleType_RULE_TYPE_FORBID_PATTERN:
		return "FORBID_PATTERN"
	case commonv1.RuleType_RULE_TYPE_FORBID_CONFIG:
		return "FORBID_CONFIG"
	case commonv1.RuleType_RULE_TYPE_FORBID_PATH:
		return "FORBID_PATH"
	case commonv1.RuleType_RULE_TYPE_REQUIRE_PATH:
		return "REQUIRE_PATH"
	case commonv1.RuleType_RULE_TYPE_REQUIRE_TEST:
		return "REQUIRE_TEST"
	case commonv1.RuleType_RULE_TYPE_ALLOWED_DIRS:
		return "ALLOWED_DIRS"
	default:
		return ""
	}
}

func fromProtoSeverity(s commonv1.Severity) string {
	switch s {
	case commonv1.Severity_SEVERITY_CRITICAL:
		return "CRITICAL"
	case commonv1.Severity_SEVERITY_WARNING:
		return "WARNING"
	default:
		return ""
	}
}

func toProtoSeverity(s string) commonv1.Severity {
	switch s {
	case "CRITICAL":
		return commonv1.Severity_SEVERITY_CRITICAL
	case "WARNING":
		return commonv1.Severity_SEVERITY_WARNING
	default:
		return commonv1.Severity_SEVERITY_UNSPECIFIED
	}
}

func fromProtoContractStatus(s commonv1.ContractStatus) string {
	switch s {
	case commonv1.ContractStatus_CONTRACT_STATUS_READY:
		return "READY"
	case commonv1.ContractStatus_CONTRACT_STATUS_STALE:
		return "STALE"
	case commonv1.ContractStatus_CONTRACT_STATUS_CONFLICT_PENDING:
		return "CONFLICT_PENDING"
	default:
		return ""
	}
}

func fromProtoVerifyMode(m commonv1.VerificationMode) string {
	switch m {
	case commonv1.VerificationMode_VERIFICATION_MODE_AUTHORITATIVE:
		return "AUTHORITATIVE"
	case commonv1.VerificationMode_VERIFICATION_MODE_OFFLINE_CACHED:
		return "OFFLINE_CACHED"
	default:
		return ""
	}
}

func toProtoVerifyMode(m string) commonv1.VerificationMode {
	switch m {
	case "AUTHORITATIVE":
		return commonv1.VerificationMode_VERIFICATION_MODE_AUTHORITATIVE
	case "OFFLINE_CACHED":
		return commonv1.VerificationMode_VERIFICATION_MODE_OFFLINE_CACHED
	default:
		return commonv1.VerificationMode_VERIFICATION_MODE_UNSPECIFIED
	}
}

func toProtoVerdict(v string) commonv1.Verdict {
	switch v {
	case "PASS":
		return commonv1.Verdict_VERDICT_PASS
	case "FAIL":
		return commonv1.Verdict_VERDICT_FAIL
	case "INVALIDATED":
		return commonv1.Verdict_VERDICT_INVALIDATED
	default:
		return commonv1.Verdict_VERDICT_UNSPECIFIED
	}
}
