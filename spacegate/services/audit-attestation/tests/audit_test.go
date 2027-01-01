package tests

import (
	"context"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/timestamppb"

	grpcserver "github.com/specgate/specgate/services/audit-attestation/internal/grpc"
	"github.com/specgate/specgate/services/audit-attestation/internal/repo"
	"github.com/specgate/specgate/services/audit-attestation/internal/signer"
	auditv1 "github.com/specgate/specgate/shared/go/gen/audit/v1"
	commonv1 "github.com/specgate/specgate/shared/go/gen/common/v1"
)

const bufConnSize = 1 << 20

type inMemoryAuditRepo struct {
	mu           sync.Mutex
	seq          int
	attestations map[string]*auditv1.Attestation
	entries      []*auditv1.AuditEntry
}

func newInMemoryAuditRepo() *inMemoryAuditRepo {
	return &inMemoryAuditRepo{
		attestations: make(map[string]*auditv1.Attestation),
	}
}

func (m *inMemoryAuditRepo) SaveAttestation(_ context.Context, in repo.SaveAttestationInput) (*auditv1.Attestation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.seq++
	att := &auditv1.Attestation{
		Id:             fmt.Sprintf("att-%d", m.seq),
		TenantId:       in.TenantID,
		RepositoryId:   in.RepositoryID,
		BaseSha:        in.BaseSHA,
		HeadSha:        in.HeadSHA,
		PolicyTreeHash: in.PolicyTreeHash,
		ContractHash:   in.ContractHash,
		DiffHash:       in.DiffHash,
		Verdict:        commonv1.Verdict_VERDICT_PASS,
		SigningKeyId:   in.SigningKeyID,
		SignatureB64:   in.SignatureB64,
		StatementJson:  in.StatementJSON,
		CreatedAt:      timestamppb.New(time.Now().UTC()),
	}
	key := in.TenantID + "|" + in.RepositoryID + "|" + in.HeadSHA
	m.attestations[key] = att
	m.entries = append(m.entries, &auditv1.AuditEntry{
		Id:           fmt.Sprintf("log-%d", m.seq),
		Actor:        in.Actor,
		Action:       "ATTESTATION_SIGNED",
		ResourceType: "attestation",
		ResourceId:   att.Id,
		CreatedAt:    att.CreatedAt,
	})
	return att, nil
}

func (m *inMemoryAuditRepo) LatestAttestation(_ context.Context, tenantID, repoID, headSHA string) (*auditv1.Attestation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	att, ok := m.attestations[tenantID+"|"+repoID+"|"+headSHA]
	if !ok {
		return nil, repo.ErrNotFound
	}
	return att, nil
}

func (m *inMemoryAuditRepo) ListAuditTrail(_ context.Context, _, _ string, limit int) ([]*auditv1.AuditEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if limit <= 0 || limit > len(m.entries) {
		return append([]*auditv1.AuditEntry(nil), m.entries...), nil
	}
	return append([]*auditv1.AuditEntry(nil), m.entries[:limit]...), nil
}

func (m *inMemoryAuditRepo) Health(_ context.Context) error { return nil }
func (m *inMemoryAuditRepo) Close() error                   { return nil }

func TestAuditSignVerifyAndTamperDetection(t *testing.T) {
	edSigner, err := signer.NewEd25519Signer("")
	if err != nil {
		t.Fatal(err)
	}
	memRepo := newInMemoryAuditRepo()

	lis := bufconn.Listen(bufConnSize)
	srv := grpcserver.NewServer(memRepo, edSigner)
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

	client := auditv1.NewAuditServiceClient(conn)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tenant := &commonv1.TenantContext{TenantId: "tenant-1", Actor: "verifier-svc"}
	signResp, err := client.SignAttestation(ctx, &auditv1.SignAttestationRequest{
		Tenant:       tenant,
		EvidenceHash: "ev-hash-1",
		Scorecard: &commonv1.Scorecard{
			TenantId:       "tenant-1",
			RepositoryId:   "repo-1",
			BaseSha:        "base-sha",
			HeadSha:        "head-sha",
			PolicyTreeHash: "tree-hash",
			ContractHash:   "contract-hash",
			DiffHash:       "diff-hash",
			Verdict:        commonv1.Verdict_VERDICT_PASS,
		},
	})
	if err != nil || signResp.GetAttestation().GetSignatureB64() == "" {
		t.Fatalf("SignAttestation failed: %+v err=%v", signResp, err)
	}

	verifyResp, err := client.VerifyAttestation(ctx, &auditv1.VerifyAttestationRequest{
		Tenant: tenant, RepositoryId: "repo-1", HeadSha: "head-sha",
	})
	if err != nil || !verifyResp.GetValid() {
		t.Fatalf("expected valid attestation, got %+v err=%v", verifyResp, err)
	}

	// Tamper with stored statement JSON -> signature verification must fail!
	memRepo.mu.Lock()
	memRepo.attestations["tenant-1|repo-1|head-sha"].StatementJson = []byte(`{"verdict":"TAMPERED"}`)
	memRepo.mu.Unlock()

	tamperedResp, err := client.VerifyAttestation(ctx, &auditv1.VerifyAttestationRequest{
		Tenant: tenant, RepositoryId: "repo-1", HeadSha: "head-sha",
	})
	if err != nil || tamperedResp.GetValid() {
		t.Fatalf("expected tampered attestation to fail verification, got valid=%v err=%v", tamperedResp.GetValid(), err)
	}

	trailResp, err := client.ListAuditTrail(ctx, &auditv1.ListAuditTrailRequest{Tenant: tenant, RepositoryId: "repo-1"})
	if err != nil || len(trailResp.GetEntries()) != 1 {
		t.Fatalf("expected 1 audit entry, got %d err=%v", len(trailResp.GetEntries()), err)
	}
}
