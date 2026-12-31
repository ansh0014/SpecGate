package tests

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/specgate/specgate/services/verifier/internal/server"
	"github.com/specgate/specgate/services/verifier/internal/store"
	"github.com/specgate/specgate/services/verifier/internal/verifier"
	commonv1 "github.com/specgate/specgate/shared/go/gen/common/v1"
	verifierv1 "github.com/specgate/specgate/shared/go/gen/verifier/v1"
)

const bufConnSize = 1 << 20

func startTestGRPCServer(t *testing.T) (verifierv1.VerifierServiceClient, healthpb.HealthClient, func()) {
	t.Helper()

	lis := bufconn.Listen(bufConnSize)
	pool := verifier.NewPool(2, 16)
	grpcSrv := server.NewGRPCServer(pool, &store.Store{})

	go func() {
		_ = grpcSrv.Serve(lis)
	}()

	conn, err := grpc.NewClient(
		"passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return lis.DialContext(ctx)
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		grpcSrv.Stop()
		pool.Shutdown()
		t.Fatalf("grpc dial failed: %v", err)
	}

	cleanup := func() {
		_ = conn.Close()
		grpcSrv.GracefulStop()
		pool.Shutdown()
		_ = lis.Close()
	}
	return verifierv1.NewVerifierServiceClient(conn), healthpb.NewHealthClient(conn), cleanup
}

func sampleProtoContract(rules []*commonv1.GuardrailRule) *commonv1.ContextContract {
	return &commonv1.ContextContract{
		TenantId:          "tenant-1",
		RepositoryId:      "repo-1",
		PolicyRevision:    1,
		PolicyTreeHash:    strings.Repeat("a", 40),
		ContractHash:      strings.Repeat("b", 64),
		SourceFingerprint: strings.Repeat("c", 64),
		Status:            commonv1.ContractStatus_CONTRACT_STATUS_READY,
		Guardrails:        rules,
		CompiledAt:        timestamppb.New(time.Now().UTC()),
	}
}

func TestGRPCVerifyDiffAndHealth(t *testing.T) {
	client, healthClient, cleanup := startTestGRPCServer(t)
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	healthResp, err := healthClient.Check(ctx, &healthpb.HealthCheckRequest{})
	if err != nil || healthResp.GetStatus() != healthpb.HealthCheckResponse_SERVING {
		t.Fatalf("expected SERVING health, got %v (err=%v)", healthResp, err)
	}

	contract := sampleProtoContract([]*commonv1.GuardrailRule{
		{
			Id:         "no-todo",
			Type:       commonv1.RuleType_RULE_TYPE_FORBID_PATTERN,
			Pattern:    `TODO`,
			Severity:   commonv1.Severity_SEVERITY_CRITICAL,
			SourceTier: 1,
			SourceRef:  ".specgate/rules.md",
		},
	})

	failResp, err := client.VerifyDiff(ctx, &verifierv1.VerifyDiffRequest{
		Tenant:      &commonv1.TenantContext{TenantId: "tenant-1"},
		Contract:    contract,
		BaseSha:     "abc123",
		HeadSha:     "def456",
		Mode:        commonv1.VerificationMode_VERIFICATION_MODE_AUTHORITATIVE,
		UnifiedDiff: []byte("diff --git a/app.go b/app.go\n+++ b/app.go\n@@ -0,0 +1 @@\n+// TODO: broken\n"),
	})
	if err != nil {
		t.Fatalf("VerifyDiff failed: %v", err)
	}
	if failResp.GetScorecard().GetVerdict() != commonv1.Verdict_VERDICT_FAIL {
		t.Fatalf("expected FAIL verdict, got %v", failResp.GetScorecard().GetVerdict())
	}

	passResp, err := client.VerifyDiff(ctx, &verifierv1.VerifyDiffRequest{
		Tenant:      &commonv1.TenantContext{TenantId: "tenant-1"},
		Contract:    contract,
		BaseSha:     "abc123",
		HeadSha:     "def456",
		Mode:        commonv1.VerificationMode_VERIFICATION_MODE_AUTHORITATIVE,
		UnifiedDiff: []byte("diff --git a/app.go b/app.go\n+++ b/app.go\n@@ -0,0 +1 @@\n+package main\n"),
	})
	if err != nil {
		t.Fatalf("VerifyDiff pass case failed: %v", err)
	}
	if passResp.GetScorecard().GetVerdict() != commonv1.Verdict_VERDICT_PASS {
		t.Fatalf("expected PASS verdict, got %v", passResp.GetScorecard().GetVerdict())
	}
}

func TestGRPCVerifyStreamMultiChunkWithAST(t *testing.T) {
	client, _, cleanup := startTestGRPCServer(t)
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	stream, err := client.VerifyStream(ctx)
	if err != nil {
		t.Fatalf("VerifyStream open failed: %v", err)
	}

	contract := sampleProtoContract([]*commonv1.GuardrailRule{
		{
			Id:         "no-fmt",
			Type:       commonv1.RuleType_RULE_TYPE_FORBID_IMPORT,
			Pattern:    "fmt",
			Severity:   commonv1.Severity_SEVERITY_CRITICAL,
			SourceTier: 1,
			SourceRef:  ".specgate/rules.md",
		},
	})

	chunks := []*verifierv1.VerifyStreamChunk{
		{
			Part: &verifierv1.VerifyStreamChunk_Metadata{
				Metadata: &verifierv1.VerifyDiffRequest{
					Tenant:   &commonv1.TenantContext{TenantId: "tenant-1"},
					Contract: contract,
					BaseSha:  "abc123",
					HeadSha:  "def456",
					Mode:     commonv1.VerificationMode_VERIFICATION_MODE_AUTHORITATIVE,
				},
			},
		},
		{
			Part: &verifierv1.VerifyStreamChunk_DiffChunk{
				DiffChunk: []byte("diff --git a/main.go b/main.go\n+++ b/main.go\n"),
			},
		},
		{
			Part: &verifierv1.VerifyStreamChunk_DiffChunk{
				DiffChunk: []byte("@@ -0,0 +1,3 @@\n+package main\n+import \"fmt\"\n+func main() { fmt.Println(\"hi\") }\n"),
			},
		},
		{
			Part: &verifierv1.VerifyStreamChunk_AstFile{
				AstFile: &verifierv1.SourceFile{
					Path:    "main.go",
					Content: []byte("package main\nimport \"fmt\"\nfunc main() { fmt.Println(\"hi\") }\n"),
				},
			},
		},
	}

	for _, chunk := range chunks {
		if err := stream.Send(chunk); err != nil {
			t.Fatalf("stream.Send failed: %v", err)
		}
	}

	resp, err := stream.CloseAndRecv()
	if err != nil {
		t.Fatalf("stream.CloseAndRecv failed: %v", err)
	}
	if resp.GetScorecard().GetVerdict() != commonv1.Verdict_VERDICT_FAIL {
		t.Fatalf("expected FAIL verdict from VerifyStream, got %v", resp.GetScorecard().GetVerdict())
	}
	if resp.GetScorecard().GetCriticalFailures() < 1 {
		t.Fatalf("expected at least 1 critical failure, got %d", resp.GetScorecard().GetCriticalFailures())
	}
}
