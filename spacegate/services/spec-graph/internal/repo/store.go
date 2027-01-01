package repo

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/specgate/specgate/services/spec-graph/internal/graph"
	"github.com/specgate/specgate/shared/go/config"
	commonv1 "github.com/specgate/specgate/shared/go/gen/common/v1"
	eventsv1 "github.com/specgate/specgate/shared/go/gen/events/v1"
)

const (
	connMaxLifetime    = 30 * time.Minute
	specEventsTopic    = "specgate.spec.events"
	eventSchemaVersion = 1
)

var (
	ErrRevisionConflict = errors.New("optimistic concurrency conflict: expected_revision mismatch")
	ErrCycleDetected    = errors.New("edge rejected: would introduce a cycle in spec graph")
)

type UpsertNodeInput struct {
	TenantID         string
	RepositoryID     string
	NodeID           string
	NodeType         string
	Ref              string
	ExpectedRevision uint64
	PayloadJSON      []byte
	ExpiresAt        *time.Time
}

type UpsertEdgeInput struct {
	TenantID   string
	FromNodeID string
	ToNodeID   string
	EdgeType   string
}

type ApproveExceptionInput struct {
	TenantID     string
	RepositoryID string
	RuleID       string
	PathGlob     string
	Reason       string
	ApprovedBy   string
	ExpiresAt    time.Time
}

type EffectivePolicy struct {
	PolicyRevision   uint64
	PolicyTreeHash   string
	Guardrails       []*commonv1.GuardrailRule
	ActiveExceptions []*commonv1.PolicyException
}

// Repository abstracts Neon PostgreSQL persistence for SpecGraphService.
type Repository interface {
	UpsertNode(ctx context.Context, input UpsertNodeInput) (nodeID string, revision uint64, err error)
	UpsertEdge(ctx context.Context, input UpsertEdgeInput) (edgeID string, err error)
	ApproveException(ctx context.Context, input ApproveExceptionInput) (*commonv1.PolicyException, error)
	ResolveEffectivePolicy(ctx context.Context, tenantID, repositoryID string, scope []string) (EffectivePolicy, error)
	Health(ctx context.Context) error
	Close() error
}

type Store struct {
	db *sql.DB
}

func Open(ctx context.Context, dbCfg config.DatabaseConfig) (*Store, error) {
	if dbCfg.URL == "" {
		return &Store{}, nil
	}

	db, err := sql.Open("pgx", dbCfg.URL)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(dbCfg.MaxConns)
	db.SetMaxIdleConns(dbCfg.MinConns)
	db.SetConnMaxLifetime(connMaxLifetime)

	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("postgres connectivity: %w", err)
	}
	return &Store{db: db}, nil
}

func (s *Store) Health(ctx context.Context) error {
	if s.db == nil {
		return nil
	}
	return s.db.PingContext(ctx)
}

func (s *Store) Close() error {
	if s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) UpsertNode(ctx context.Context, input UpsertNodeInput) (string, uint64, error) {
	if s.db == nil {
		return "", 0, errors.New("database is not configured")
	}

	payload := input.PayloadJSON
	if len(payload) == 0 {
		payload = []byte("{}")
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = tx.Rollback() }()

	var (
		nodeID   string
		revision uint64
	)

	if input.NodeID == "" {
		err = tx.QueryRowContext(ctx, `
			INSERT INTO spec_nodes (tenant_id, repository_id, node_type, ref, payload, expires_at)
			VALUES ($1, $2, $3, $4, $5::jsonb, $6)
			RETURNING id::text, revision`,
			input.TenantID, input.RepositoryID, input.NodeType, input.Ref, string(payload), input.ExpiresAt,
		).Scan(&nodeID, &revision)
		if err != nil {
			return "", 0, err
		}
	} else {
		err = tx.QueryRowContext(ctx, `
			UPDATE spec_nodes
			SET node_type = $1, ref = $2, payload = $3::jsonb, expires_at = $4, revision = revision + 1
			WHERE id = $5 AND tenant_id = $6 AND revision = $7
			RETURNING id::text, revision`,
			input.NodeType, input.Ref, string(payload), input.ExpiresAt,
			input.NodeID, input.TenantID, input.ExpectedRevision,
		).Scan(&nodeID, &revision)
		if errors.Is(err, sql.ErrNoRows) {
			return "", 0, ErrRevisionConflict
		}
		if err != nil {
			return "", 0, err
		}
	}

	if err := writeSpecOutboxEvent(ctx, tx, "SpecGraphUpdated", input.TenantID, input.RepositoryID, "spec_node", nodeID, revision, &eventsv1.SpecificationEvent{
		RepositoryId:   input.RepositoryID,
		SpecRef:        input.Ref,
		PolicyRevision: revision,
	}); err != nil {
		return "", 0, err
	}

	if err := tx.Commit(); err != nil {
		return "", 0, err
	}
	return nodeID, revision, nil
}

func (s *Store) UpsertEdge(ctx context.Context, input UpsertEdgeInput) (string, error) {
	if s.db == nil {
		return "", errors.New("database is not configured")
	}
	if input.FromNodeID == input.ToNodeID {
		return "", ErrCycleDetected
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()

	if input.EdgeType == "SUPERSEDES" || input.EdgeType == "DEPENDS_ON" {
		var reachesFrom bool
		err := tx.QueryRowContext(ctx, `
			WITH RECURSIVE reach(node_id) AS (
				SELECT to_node_id FROM spec_edges
				WHERE tenant_id = $1 AND from_node_id = $2 AND edge_type = $3
				UNION
				SELECT e.to_node_id FROM spec_edges e
				JOIN reach r ON e.from_node_id = r.node_id
				WHERE e.tenant_id = $1 AND e.edge_type = $3
			)
			SELECT EXISTS(SELECT 1 FROM reach WHERE node_id = $4)`,
			input.TenantID, input.ToNodeID, input.EdgeType, input.FromNodeID,
		).Scan(&reachesFrom)
		if err != nil {
			return "", err
		}
		if reachesFrom {
			return "", ErrCycleDetected
		}
	}

	var edgeID string
	err = tx.QueryRowContext(ctx, `
		INSERT INTO spec_edges (tenant_id, from_node_id, to_node_id, edge_type)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (tenant_id, from_node_id, to_node_id, edge_type)
		DO UPDATE SET edge_type = EXCLUDED.edge_type
		RETURNING id::text`,
		input.TenantID, input.FromNodeID, input.ToNodeID, input.EdgeType,
	).Scan(&edgeID)
	if err != nil {
		return "", err
	}

	if input.EdgeType == "SUPERSEDES" {
		var repoID, supersededRef string
		err = tx.QueryRowContext(ctx, `
			UPDATE spec_nodes
			SET status = 'SUPERSEDED', revision = revision + 1
			WHERE id = $1 AND tenant_id = $2
			RETURNING repository_id::text, ref`,
			input.ToNodeID, input.TenantID,
		).Scan(&repoID, &supersededRef)
		if err != nil {
			return "", err
		}

		if err := writeSpecOutboxEvent(ctx, tx, "SpecificationSuperseded", input.TenantID, repoID, "spec_node", input.ToNodeID, 1, &eventsv1.SpecificationEvent{
			RepositoryId:  repoID,
			SupersededRef: supersededRef,
		}); err != nil {
			return "", err
		}
	}

	if err := tx.Commit(); err != nil {
		return "", err
	}
	return edgeID, nil
}

func (s *Store) ApproveException(ctx context.Context, input ApproveExceptionInput) (*commonv1.PolicyException, error) {
	if s.db == nil {
		return nil, errors.New("database is not configured")
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var exceptionID string
	err = tx.QueryRowContext(ctx, `
		INSERT INTO policy_exceptions (tenant_id, repository_id, rule_id, path_glob, reason, approved_by, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id::text`,
		input.TenantID, input.RepositoryID, input.RuleID, input.PathGlob, input.Reason, input.ApprovedBy, input.ExpiresAt,
	).Scan(&exceptionID)
	if err != nil {
		return nil, err
	}

	var newRevision uint64
	err = tx.QueryRowContext(ctx, `
		UPDATE repositories
		SET policy_revision = policy_revision + 1
		WHERE id = $1 AND tenant_id = $2
		RETURNING policy_revision`,
		input.RepositoryID, input.TenantID,
	).Scan(&newRevision)
	if err != nil {
		return nil, err
	}

	if err := writeSpecOutboxEvent(ctx, tx, "PolicyExceptionApproved", input.TenantID, input.RepositoryID, "policy_exception", exceptionID, newRevision, &eventsv1.SpecificationEvent{
		RepositoryId:   input.RepositoryID,
		PolicyRevision: newRevision,
		ExceptionId:    exceptionID,
	}); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	return &commonv1.PolicyException{
		Id:         exceptionID,
		RuleId:     input.RuleID,
		PathGlob:   input.PathGlob,
		Reason:     input.Reason,
		ApprovedBy: input.ApprovedBy,
		ExpiresAt:  timestamppb.New(input.ExpiresAt),
	}, nil
}

func (s *Store) ResolveEffectivePolicy(ctx context.Context, tenantID, repositoryID string, scope []string) (EffectivePolicy, error) {
	if s.db == nil {
		return EffectivePolicy{}, errors.New("database is not configured")
	}

	var (
		policyRevision uint64
		treeHash       sql.NullString
	)
	err := s.db.QueryRowContext(ctx, `
		SELECT policy_revision, policy_tree_hash
		FROM repositories
		WHERE tenant_id = $1 AND id = $2`,
		tenantID, repositoryID,
	).Scan(&policyRevision, &treeHash)
	if err != nil {
		return EffectivePolicy{}, err
	}

	nodes, err := s.loadRepoNodes(ctx, tenantID, repositoryID)
	if err != nil {
		return EffectivePolicy{}, err
	}
	edges, err := s.loadRepoEdges(ctx, tenantID, repositoryID)
	if err != nil {
		return EffectivePolicy{}, err
	}
	exceptions, err := s.loadActiveExceptions(ctx, tenantID, repositoryID)
	if err != nil {
		return EffectivePolicy{}, err
	}

	return EffectivePolicy{
		PolicyRevision:   policyRevision,
		PolicyTreeHash:   treeHash.String,
		Guardrails:       graph.ResolveActiveRules(nodes, edges, scope, time.Now().UTC()),
		ActiveExceptions: exceptions,
	}, nil
}

func (s *Store) loadRepoNodes(ctx context.Context, tenantID, repositoryID string) ([]graph.Node, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id::text, node_type, ref, status, revision, payload, expires_at
		FROM spec_nodes
		WHERE tenant_id = $1 AND repository_id = $2`,
		tenantID, repositoryID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var nodes []graph.Node
	for rows.Next() {
		var (
			n       graph.Node
			expires sql.NullTime
		)
		if err := rows.Scan(&n.ID, &n.NodeType, &n.Ref, &n.Status, &n.Revision, &n.Payload, &expires); err != nil {
			return nil, err
		}
		if expires.Valid {
			t := expires.Time.UTC()
			n.ExpiresAt = &t
		}
		nodes = append(nodes, n)
	}
	return nodes, rows.Err()
}

func (s *Store) loadRepoEdges(ctx context.Context, tenantID, repositoryID string) ([]graph.Edge, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT e.id::text, e.from_node_id::text, e.to_node_id::text, e.edge_type
		FROM spec_edges e
		JOIN spec_nodes n ON n.id = e.from_node_id
		WHERE e.tenant_id = $1 AND n.repository_id = $2`,
		tenantID, repositoryID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var edges []graph.Edge
	for rows.Next() {
		var e graph.Edge
		if err := rows.Scan(&e.ID, &e.FromNodeID, &e.ToNodeID, &e.EdgeType); err != nil {
			return nil, err
		}
		edges = append(edges, e)
	}
	return edges, rows.Err()
}

func (s *Store) loadActiveExceptions(ctx context.Context, tenantID, repositoryID string) ([]*commonv1.PolicyException, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id::text, rule_id, path_glob, reason, approved_by, expires_at
		FROM policy_exceptions
		WHERE tenant_id = $1 AND repository_id = $2 AND revoked_at IS NULL AND expires_at > NOW()
		ORDER BY created_at DESC`,
		tenantID, repositoryID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	exceptions := []*commonv1.PolicyException{}
	for rows.Next() {
		var (
			id, ruleID, pathGlob, reason, approvedBy string
			expiresAt                                time.Time
		)
		if err := rows.Scan(&id, &ruleID, &pathGlob, &reason, &approvedBy, &expiresAt); err != nil {
			return nil, err
		}
		exceptions = append(exceptions, &commonv1.PolicyException{
			Id:         id,
			RuleId:     ruleID,
			PathGlob:   pathGlob,
			Reason:     reason,
			ApprovedBy: approvedBy,
			ExpiresAt:  timestamppb.New(expiresAt.UTC()),
		})
	}
	return exceptions, rows.Err()
}

func writeSpecOutboxEvent(
	ctx context.Context,
	tx *sql.Tx,
	eventType, tenantID, repoID, aggregateType, aggregateID string,
	revision uint64,
	specEvent *eventsv1.SpecificationEvent,
) error {
	eventID, err := newUUIDv4()
	if err != nil {
		return err
	}
	correlationID, err := newUUIDv4()
	if err != nil {
		return err
	}
	inner, err := proto.Marshal(specEvent)
	if err != nil {
		return err
	}
	envelope, err := proto.Marshal(&eventsv1.EventEnvelope{
		EventId:           eventID,
		EventType:         eventType,
		SchemaVersion:     eventSchemaVersion,
		TenantId:          tenantID,
		RepositoryId:      repoID,
		AggregateType:     aggregateType,
		AggregateId:       aggregateID,
		AggregateRevision: revision,
		CorrelationId:     correlationID,
		OccurredAt:        timestamppb.New(time.Now().UTC()),
		Payload:           inner,
	})
	if err != nil {
		return err
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO outbox_events (
			event_id, event_type, schema_version, topic, partition_key,
			tenant_id, repository_id, aggregate_type, aggregate_id,
			aggregate_revision, correlation_id, traceparent, payload
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
		eventID, eventType, eventSchemaVersion, specEventsTopic, tenantID+":"+repoID,
		tenantID, repoID, aggregateType, aggregateID,
		revision, correlationID, "", envelope,
	)
	return err
}

func newUUIDv4() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	raw[6] = (raw[6] & 0x0f) | 0x40
	raw[8] = (raw[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		raw[0:4], raw[4:6], raw[6:8], raw[8:10], raw[10:16]), nil
}
