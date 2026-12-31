package clients

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	commonv1 "github.com/specgate/specgate/shared/go/gen/common/v1"
	identityv1 "github.com/specgate/specgate/shared/go/gen/identity/v1"
	verifierv1 "github.com/specgate/specgate/shared/go/gen/verifier/v1"
	"github.com/specgate/specgate/shared/go/types"
)

const (
	grpcVerifyTimeout = 10 * time.Second
	grpcAuthTimeout   = 5 * time.Second
	maxRequestBytes   = 5 << 20
	roundRobinConfig  = `{"loadBalancingPolicy":"round_robin"}`
)

// GRPCClients holds persistent HTTP/2 gRPC connections to internal Tier 2 services.
type GRPCClients struct {
	Identity     identityv1.IdentityServiceClient
	Verifier     verifierv1.VerifierServiceClient
	identityConn *grpc.ClientConn
	verifierConn *grpc.ClientConn
}

func DialGRPC(identityAddr, verifierAddr string) (*GRPCClients, error) {
	out := &GRPCClients{}
	opts := []grpc.DialOption{
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultServiceConfig(roundRobinConfig),
	}

	if identityAddr != "" {
		conn, err := grpc.NewClient(identityAddr, opts...)
		if err != nil {
			return nil, err
		}
		out.identityConn = conn
		out.Identity = identityv1.NewIdentityServiceClient(conn)
	}

	if verifierAddr != "" {
		conn, err := grpc.NewClient(verifierAddr, opts...)
		if err != nil {
			_ = out.Close()
			return nil, err
		}
		out.verifierConn = conn
		out.Verifier = verifierv1.NewVerifierServiceClient(conn)
	}

	return out, nil
}

func (c *GRPCClients) Close() error {
	if c == nil {
		return nil
	}
	var firstErr error
	if c.identityConn != nil {
		if err := c.identityConn.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if c.verifierConn != nil {
		if err := c.verifierConn.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// HandleIssueToken exchanges an API key for a short-lived Ed25519 JWT via IdentityService.
func HandleIssueToken(w http.ResponseWriter, r *http.Request, identityClient identityv1.IdentityServiceClient) {
	apiKey := strings.TrimSpace(r.Header.Get("X-API-Key"))
	if apiKey == "" {
		var body struct {
			APIKey string `json:"apiKey"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err == nil {
			apiKey = strings.TrimSpace(body.APIKey)
		}
	}
	if apiKey == "" {
		writeGatewayError(w, http.StatusBadRequest, "INVALID_REQUEST", "apiKey or X-API-Key header is required")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), grpcAuthTimeout)
	defer cancel()

	resp, err := identityClient.IssueToken(ctx, &identityv1.IssueTokenRequest{ApiKey: apiKey})
	if err != nil {
		writeGRPCError(w, err)
		return
	}

	writeGatewayJSON(w, http.StatusOK, map[string]string{
		"accessToken": resp.GetAccessToken(),
		"expiresAt":   resp.GetExpiresAt().AsTime().UTC().Format(time.RFC3339),
	})
}

// HandleVerifyGRPC forwards verification over gRPC with the authenticated TenantContext enforced.
func HandleVerifyGRPC(
	w http.ResponseWriter,
	r *http.Request,
	verifierClient verifierv1.VerifierServiceClient,
	tenant *commonv1.TenantContext,
) {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)
	var req types.VerifyRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeGatewayError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
		return
	}

	// Always enforce verified tenant identity; never trust client-supplied tenantId.
	if tenant != nil && tenant.GetTenantId() != "" {
		req.TenantID = tenant.GetTenantId()
		req.Contract.TenantID = tenant.GetTenantId()
	}

	protoReq, err := toProtoVerifyRequest(req, tenant)
	if err != nil {
		writeGatewayError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), grpcVerifyTimeout)
	defer cancel()

	resp, err := verifierClient.VerifyDiff(ctx, protoReq)
	if err != nil {
		writeGRPCError(w, err)
		return
	}

	writeGatewayJSON(w, http.StatusOK, fromProtoScorecard(resp.GetScorecard()))
}

func toProtoVerifyRequest(req types.VerifyRequest, tenant *commonv1.TenantContext) (*verifierv1.VerifyDiffRequest, error) {
	compiledAt, err := time.Parse(time.RFC3339Nano, req.Contract.CompiledAt)
	if err != nil {
		return nil, errors.New("contract.compiledAt must be RFC3339")
	}

	guardrails := make([]*commonv1.GuardrailRule, 0, len(req.Contract.Guardrails))
	for _, g := range req.Contract.Guardrails {
		guardrails = append(guardrails, &commonv1.GuardrailRule{
			Id:         g.ID,
			Type:       toProtoRuleType(g.Type),
			Pattern:    g.Pattern,
			Severity:   toProtoSeverity(g.Severity),
			SourceTier: uint32(g.SourceTier),
			SourceRef:  g.SourceRef,
			Rationale:  g.Rationale,
		})
	}

	astFiles := make([]*verifierv1.SourceFile, 0, len(req.Files))
	for path, content := range req.Files {
		astFiles = append(astFiles, &verifierv1.SourceFile{Path: path, Content: []byte(content)})
	}

	evidence := make([]*commonv1.ACEvidence, 0, len(req.ACEvidence))
	for _, ac := range req.ACEvidence {
		evidence = append(evidence, &commonv1.ACEvidence{CriterionId: ac.CriterionID, Evidence: ac.Evidence})
	}

	return &verifierv1.VerifyDiffRequest{
		Tenant: tenant,
		Contract: &commonv1.ContextContract{
			TenantId:          req.Contract.TenantID,
			RepositoryId:      req.Contract.RepositoryID,
			Scope:             req.Contract.Scope,
			PolicyRevision:    req.Contract.PolicyRevision,
			PolicyTreeHash:    req.Contract.PolicyTreeHash,
			ContractHash:      req.Contract.ContractHash,
			SourceFingerprint: req.Contract.SourceFingerprint,
			Status:            toProtoContractStatus(req.Contract.Status),
			Guardrails:        guardrails,
			CompiledAt:        timestamppb.New(compiledAt),
		},
		BaseSha:         req.BaseSHA,
		HeadSha:         req.HeadSHA,
		PrUrl:           req.PRURL,
		Mode:            toProtoMode(req.Mode),
		VerifierVersion: req.VerifierVersion,
		UnifiedDiff:     []byte(req.UnifiedDiff),
		AcEvidence:      evidence,
		AstFiles:        astFiles,
	}, nil
}

func fromProtoScorecard(card *commonv1.Scorecard) types.Scorecard {
	if card == nil {
		return types.Scorecard{}
	}
	violations := make([]types.Violation, 0, len(card.GetViolations()))
	for _, v := range card.GetViolations() {
		violations = append(violations, types.Violation{
			RuleID:   v.GetRuleId(),
			Severity: strings.TrimPrefix(v.GetSeverity().String(), "SEVERITY_"),
			File:     v.GetFile(),
			Line:     int(v.GetLine()),
			Message:  v.GetMessage(),
		})
	}
	evidence := make([]types.ACEvidence, 0, len(card.GetAcEvidence()))
	for _, ac := range card.GetAcEvidence() {
		evidence = append(evidence, types.ACEvidence{CriterionID: ac.GetCriterionId(), Evidence: ac.GetEvidence()})
	}
	return types.Scorecard{
		TenantID:         card.GetTenantId(),
		RepositoryID:     card.GetRepositoryId(),
		Verdict:          strings.TrimPrefix(card.GetVerdict().String(), "VERDICT_"),
		Mode:             strings.TrimPrefix(card.GetMode().String(), "VERIFICATION_MODE_"),
		PolicyRevision:   card.GetPolicyRevision(),
		PolicyTreeHash:   card.GetPolicyTreeHash(),
		PolicyModified:   card.GetPolicyModified(),
		ContractHash:     card.GetContractHash(),
		BaseSHA:          card.GetBaseSha(),
		HeadSHA:          card.GetHeadSha(),
		PRURL:            card.GetPrUrl(),
		DiffHash:         card.GetDiffHash(),
		Engine:           card.GetEngine(),
		VerifierVersion:  card.GetVerifierVersion(),
		RulesEvaluated:   int(card.GetRulesEvaluated()),
		CriticalFailures: int(card.GetCriticalFailures()),
		Warnings:         int(card.GetWarnings()),
		Violations:       violations,
		ACEvidence:       evidence,
		VerifiedAt:       card.GetVerifiedAt().AsTime().UTC().Format(time.RFC3339Nano),
	}
}

func toProtoRuleType(rt string) commonv1.RuleType {
	if val, ok := commonv1.RuleType_value["RULE_TYPE_"+rt]; ok {
		return commonv1.RuleType(val)
	}
	return commonv1.RuleType_RULE_TYPE_UNSPECIFIED
}

func toProtoSeverity(s string) commonv1.Severity {
	if val, ok := commonv1.Severity_value["SEVERITY_"+s]; ok {
		return commonv1.Severity(val)
	}
	return commonv1.Severity_SEVERITY_UNSPECIFIED
}

func toProtoContractStatus(s string) commonv1.ContractStatus {
	if val, ok := commonv1.ContractStatus_value["CONTRACT_STATUS_"+s]; ok {
		return commonv1.ContractStatus(val)
	}
	return commonv1.ContractStatus_CONTRACT_STATUS_UNSPECIFIED
}

func toProtoMode(m string) commonv1.VerificationMode {
	if val, ok := commonv1.VerificationMode_value["VERIFICATION_MODE_"+m]; ok {
		return commonv1.VerificationMode(val)
	}
	return commonv1.VerificationMode_VERIFICATION_MODE_AUTHORITATIVE
}

func writeGRPCError(w http.ResponseWriter, err error) {
	st, ok := status.FromError(err)
	if !ok {
		writeGatewayError(w, http.StatusInternalServerError, "INTERNAL", err.Error())
		return
	}
	switch st.Code() {
	case codes.InvalidArgument:
		writeGatewayError(w, http.StatusBadRequest, "INVALID_REQUEST", st.Message())
	case codes.Unauthenticated:
		writeGatewayError(w, http.StatusUnauthorized, "UNAUTHENTICATED", st.Message())
	case codes.FailedPrecondition:
		writeGatewayError(w, http.StatusConflict, "CONTRACT_STALE", st.Message())
	case codes.ResourceExhausted:
		writeGatewayError(w, http.StatusServiceUnavailable, "RESOURCE_EXHAUSTED", st.Message())
	case codes.Unavailable, codes.DeadlineExceeded:
		writeGatewayError(w, http.StatusServiceUnavailable, "UPSTREAM_UNAVAILABLE", st.Message())
	default:
		writeGatewayError(w, http.StatusInternalServerError, "INTERNAL", st.Message())
	}
}

func writeGatewayJSON(w http.ResponseWriter, statusCode int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeGatewayError(w http.ResponseWriter, statusCode int, code, message string) {
	writeGatewayJSON(w, statusCode, map[string]string{"code": code, "message": message})
}
