package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/specgate/specgate/shared/go/config"
	eventsv1 "github.com/specgate/specgate/shared/go/gen/events/v1"
	"github.com/specgate/specgate/shared/go/types"
)

const (
	connMaxLifetime        = 30 * time.Minute
	verificationEventType  = "VerificationCompleted"
	verificationEventTopic = "specgate.verification.events"
	eventSchemaVersion     = 1
)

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

// CheckPolicyRevision enforces authoritative freshness for cloud release gates.
// If the repository's current policy_revision is newer than the contract, verification fails closed.
func (s *Store) CheckPolicyRevision(ctx context.Context, tenantID, repositoryID string, contractRevision uint64) error {
	if s.db == nil || tenantID == "" || repositoryID == "" {
		return nil
	}

	var currentRevision uint64
	err := s.db.QueryRowContext(
		ctx,
		`SELECT policy_revision FROM repositories WHERE tenant_id = $1 AND id = $2`,
		tenantID,
		repositoryID,
	).Scan(&currentRevision)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("check policy revision: %w", err)
	}
	if contractRevision < currentRevision {
		return types.APIError{
			Code:    "CONTRACT_STALE",
			Message: fmt.Sprintf("contract policyRevision %d is behind authoritative revision %d", contractRevision, currentRevision),
			Status:  http.StatusConflict,
		}
	}
	return nil
}

// SaveScorecard atomically inserts the scorecard and a VerificationCompleted outbox event
// inside a single PostgreSQL transaction to prevent dual-write inconsistencies.
func (s *Store) SaveScorecard(ctx context.Context, tenantID string, card types.Scorecard) error {
	if s.db == nil {
		return nil
	}
	if tenantID == "" {
		tenantID = card.TenantID
	}
	if tenantID == "" {
		return errors.New("tenantId is required when database persistence is enabled")
	}

	payload, err := json.Marshal(card)
	if err != nil {
		return err
	}
	verifiedAt, err := time.Parse(time.RFC3339Nano, card.VerifiedAt)
	if err != nil {
		return err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var scorecardID string
	err = tx.QueryRowContext(ctx, `
		INSERT INTO scorecards (
			tenant_id, repository_id, policy_revision, policy_tree_hash, policy_modified,
			contract_hash, base_sha, head_sha, pr_url, diff_hash, verdict, mode, engine,
			verifier_version, rules_evaluated, critical_failures, warnings, payload, verified_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)
		RETURNING id`,
		tenantID, card.RepositoryID, card.PolicyRevision, card.PolicyTreeHash, card.PolicyModified,
		card.ContractHash, card.BaseSHA, card.HeadSHA, nullString(card.PRURL), card.DiffHash,
		card.Verdict, card.Mode, card.Engine, card.VerifierVersion, card.RulesEvaluated,
		card.CriticalFailures, card.Warnings, payload, verifiedAt,
	).Scan(&scorecardID)
	if err != nil {
		return err
	}

	eventID, err := newUUIDv4()
	if err != nil {
		return err
	}
	correlationID, err := newUUIDv4()
	if err != nil {
		return err
	}

	envelopeBytes, err := marshalVerificationEnvelope(eventID, correlationID, tenantID, scorecardID, card, verifiedAt)
	if err != nil {
		return err
	}

	partitionKey := tenantID + ":" + card.RepositoryID
	_, err = tx.ExecContext(ctx, `
		INSERT INTO outbox_events (
			event_id, event_type, schema_version, topic, partition_key,
			tenant_id, repository_id, aggregate_type, aggregate_id,
			aggregate_revision, correlation_id, traceparent, payload
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
		eventID, verificationEventType, eventSchemaVersion, verificationEventTopic, partitionKey,
		tenantID, card.RepositoryID, "scorecard", scorecardID,
		card.PolicyRevision, correlationID, "", envelopeBytes,
	)
	if err != nil {
		return err
	}

	return tx.Commit()
}

func marshalVerificationEnvelope(
	eventID, correlationID, tenantID, scorecardID string,
	card types.Scorecard,
	occurredAt time.Time,
) ([]byte, error) {
	innerPayload, err := proto.Marshal(&eventsv1.VerificationEvent{
		RepositoryId:   card.RepositoryID,
		BaseSha:        card.BaseSHA,
		HeadSha:        card.HeadSHA,
		ContractHash:   card.ContractHash,
		DiffHash:       card.DiffHash,
		Verdict:        card.Verdict,
		PolicyModified: card.PolicyModified,
	})
	if err != nil {
		return nil, err
	}

	return proto.Marshal(&eventsv1.EventEnvelope{
		EventId:           eventID,
		EventType:         verificationEventType,
		SchemaVersion:     eventSchemaVersion,
		TenantId:          tenantID,
		RepositoryId:      card.RepositoryID,
		AggregateType:     "scorecard",
		AggregateId:       scorecardID,
		AggregateRevision: uint64(card.PolicyRevision),
		CorrelationId:     correlationID,
		OccurredAt:        timestamppb.New(occurredAt),
		Payload:           innerPayload,
	})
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

func nullString(value string) any {
	if value == "" {
		return nil
	}
	return value
}
