package tests

import (
	"context"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/specgate/specgate/services/spec-graph/internal/graph"
	grpcserver "github.com/specgate/specgate/services/spec-graph/internal/grpc"
	"github.com/specgate/specgate/services/spec-graph/internal/repo"
	commonv1 "github.com/specgate/specgate/shared/go/gen/common/v1"
	graphv1 "github.com/specgate/specgate/shared/go/gen/graph/v1"
)

const bufConnSize = 1 << 20

type inMemoryGraphRepo struct {
	mu             sync.Mutex
	seq            int
	policyRevision uint64
	nodes          map[string]graph.Node
	edges          []graph.Edge
	exceptions     []*commonv1.PolicyException
}

func newInMemoryGraphRepo() *inMemoryGraphRepo {
	return &inMemoryGraphRepo{
		policyRevision: 1,
		nodes:          make(map[string]graph.Node),
	}
}

func (m *inMemoryGraphRepo) UpsertNode(_ context.Context, in repo.UpsertNodeInput) (string, uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if in.NodeID == "" {
		m.seq++
		id := fmt.Sprintf("node-%d", m.seq)
		m.nodes[id] = graph.Node{
			ID:        id,
			NodeType:  in.NodeType,
			Ref:       in.Ref,
			Status:    "ACTIVE",
			Revision:  1,
			Payload:   in.PayloadJSON,
			ExpiresAt: in.ExpiresAt,
		}
		return id, 1, nil
	}

	existing, ok := m.nodes[in.NodeID]
	if !ok || existing.Revision != in.ExpectedRevision {
		return "", 0, repo.ErrRevisionConflict
	}
	existing.NodeType = in.NodeType
	existing.Ref = in.Ref
	existing.Payload = in.PayloadJSON
	existing.ExpiresAt = in.ExpiresAt
	existing.Revision++
	m.nodes[in.NodeID] = existing
	return in.NodeID, existing.Revision, nil
}

func (m *inMemoryGraphRepo) UpsertEdge(_ context.Context, in repo.UpsertEdgeInput) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if graph.DetectCycle(m.edges, in.FromNodeID, in.ToNodeID, in.EdgeType) {
		return "", repo.ErrCycleDetected
	}
	m.seq++
	edgeID := fmt.Sprintf("edge-%d", m.seq)
	m.edges = append(m.edges, graph.Edge{
		ID:         edgeID,
		FromNodeID: in.FromNodeID,
		ToNodeID:   in.ToNodeID,
		EdgeType:   in.EdgeType,
	})
	if in.EdgeType == "SUPERSEDES" {
		if target, ok := m.nodes[in.ToNodeID]; ok {
			target.Status = "SUPERSEDED"
			m.nodes[in.ToNodeID] = target
		}
	}
	return edgeID, nil
}

func (m *inMemoryGraphRepo) ApproveException(_ context.Context, in repo.ApproveExceptionInput) (*commonv1.PolicyException, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.seq++
	m.policyRevision++
	exc := &commonv1.PolicyException{
		Id:         fmt.Sprintf("exc-%d", m.seq),
		RuleId:     in.RuleID,
		PathGlob:   in.PathGlob,
		Reason:     in.Reason,
		ApprovedBy: in.ApprovedBy,
		ExpiresAt:  timestamppb.New(in.ExpiresAt),
	}
	m.exceptions = append(m.exceptions, exc)
	return exc, nil
}

func (m *inMemoryGraphRepo) ResolveEffectivePolicy(_ context.Context, _, _ string, scope []string) (repo.EffectivePolicy, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	nodes := make([]graph.Node, 0, len(m.nodes))
	for _, n := range m.nodes {
		nodes = append(nodes, n)
	}
	return repo.EffectivePolicy{
		PolicyRevision:   m.policyRevision,
		PolicyTreeHash:   "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Guardrails:       graph.ResolveActiveRules(nodes, m.edges, scope, time.Now().UTC()),
		ActiveExceptions: m.exceptions,
	}, nil
}

func (m *inMemoryGraphRepo) Health(_ context.Context) error { return nil }
func (m *inMemoryGraphRepo) Close() error                   { return nil }

func TestSpecGraphSupersessionDependencyExpansionAndCycles(t *testing.T) {
	memRepo := newInMemoryGraphRepo()
	lis := bufconn.Listen(bufConnSize)
	srv := grpcserver.NewServer(memRepo)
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

	client := graphv1.NewSpecGraphServiceClient(conn)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tenant := &commonv1.TenantContext{TenantId: "tenant-1", Actor: "dev-1"}

	// Create MODULE nodes: api-gateway --DEPENDS_ON--> identity-tenant
	gwMod, err := client.UpsertNode(ctx, &graphv1.UpsertNodeRequest{
		Tenant: tenant, RepositoryId: "repo-1", NodeType: graphv1.NodeType_NODE_TYPE_MODULE, Ref: "services/api-gateway",
	})
	if err != nil {
		t.Fatal(err)
	}
	idMod, err := client.UpsertNode(ctx, &graphv1.UpsertNodeRequest{
		Tenant: tenant, RepositoryId: "repo-1", NodeType: graphv1.NodeType_NODE_TYPE_MODULE, Ref: "services/identity-tenant",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.UpsertEdge(ctx, &graphv1.UpsertEdgeRequest{
		Tenant: tenant, FromNodeId: gwMod.GetNodeId(), ToNodeId: idMod.GetNodeId(), EdgeType: graphv1.EdgeType_EDGE_TYPE_DEPENDS_ON,
	}); err != nil {
		t.Fatal(err)
	}

	// Cycle check: identity-tenant --DEPENDS_ON--> api-gateway must be rejected!
	_, err = client.UpsertEdge(ctx, &graphv1.UpsertEdgeRequest{
		Tenant: tenant, FromNodeId: idMod.GetNodeId(), ToNodeId: gwMod.GetNodeId(), EdgeType: graphv1.EdgeType_EDGE_TYPE_DEPENDS_ON,
	})
	if status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("expected FailedPrecondition on cycle, got %v", err)
	}

	// Create old rule (superseded) + new rule on identity-tenant
	oldRule, err := client.UpsertNode(ctx, &graphv1.UpsertNodeRequest{
		Tenant: tenant, RepositoryId: "repo-1", NodeType: graphv1.NodeType_NODE_TYPE_RULE, Ref: "rule-old",
		PayloadJson: []byte(`{"id":"rule-old","type":"FORBID_PATTERN","pattern":"LEGACY","severity":"CRITICAL","sourceTier":1}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	newRule, err := client.UpsertNode(ctx, &graphv1.UpsertNodeRequest{
		Tenant: tenant, RepositoryId: "repo-1", NodeType: graphv1.NodeType_NODE_TYPE_RULE, Ref: "rule-new",
		PayloadJson: []byte(`{"id":"rule-new","type":"FORBID_IMPORT","pattern":"unsafe","severity":"CRITICAL","sourceTier":1}`),
	})
	if err != nil {
		t.Fatal(err)
	}

	// newRule SUPERSEDES oldRule, and newRule APPLIES_TO identity-tenant
	if _, err := client.UpsertEdge(ctx, &graphv1.UpsertEdgeRequest{
		Tenant: tenant, FromNodeId: newRule.GetNodeId(), ToNodeId: oldRule.GetNodeId(), EdgeType: graphv1.EdgeType_EDGE_TYPE_SUPERSEDES,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.UpsertEdge(ctx, &graphv1.UpsertEdgeRequest{
		Tenant: tenant, FromNodeId: newRule.GetNodeId(), ToNodeId: idMod.GetNodeId(), EdgeType: graphv1.EdgeType_EDGE_TYPE_APPLIES_TO,
	}); err != nil {
		t.Fatal(err)
	}

	// Optimistic concurrency conflict check (wrong expected_revision)
	_, err = client.UpsertNode(ctx, &graphv1.UpsertNodeRequest{
		Tenant: tenant, RepositoryId: "repo-1", NodeId: newRule.GetNodeId(),
		NodeType: graphv1.NodeType_NODE_TYPE_RULE, Ref: "rule-new", ExpectedRevision: 99,
	})
	if status.Code(err) != codes.Aborted {
		t.Fatalf("expected Aborted on revision mismatch, got %v", err)
	}

	// Approve a time-bounded exception
	if _, err := client.ApproveException(ctx, &graphv1.ApproveExceptionRequest{
		Tenant: tenant, RepositoryId: "repo-1", RuleId: "rule-new", PathGlob: "services/identity-tenant/legacy.go",
		Reason: "temporary migration", ExpiresAt: timestamppb.New(time.Now().UTC().Add(24 * time.Hour)),
	}); err != nil {
		t.Fatal(err)
	}

	// Query scope = ["services/api-gateway"]:
	// GraphRAG must traverse api-gateway --DEPENDS_ON--> identity-tenant, pull rule-new, and exclude rule-old!
	effective, err := client.ResolveEffectivePolicy(ctx, &graphv1.ResolveEffectivePolicyRequest{
		Tenant: tenant, RepositoryId: "repo-1", Scope: []string{"services/api-gateway"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(effective.GetGuardrails()) != 1 || effective.GetGuardrails()[0].GetId() != "rule-new" {
		t.Fatalf("expected only [rule-new] via DEPENDS_ON + SUPERSEDES, got %+v", effective.GetGuardrails())
	}
	if len(effective.GetActiveExceptions()) != 1 || effective.GetPolicyRevision() != 2 {
		t.Fatalf("expected 1 exception and policy_revision=2, got rev=%d exc=%d",
			effective.GetPolicyRevision(), len(effective.GetActiveExceptions()))
	}
}
