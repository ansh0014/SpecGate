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

	"github.com/specgate/specgate/shared/go/config"
	eventsv1 "github.com/specgate/specgate/shared/go/gen/events/v1"
)

const (
	connMaxLifetime    = 30 * time.Minute
	repoEventsTopic    = "specgate.repo.events"
	eventSchemaVersion = 1
)

type WebhookEvent struct {
	DeliveryID        string
	GitHubEvent       string
	DomainEventType   string
	ExternalRepoID    string
	FullName          string
	DefaultBranch     string
	BaseSHA           string
	HeadSHA           string
	PullRequestNumber uint64
}

type Repository interface {
	RecordDeliveryAndEnqueue(ctx context.Context, evt WebhookEvent) (duplicate bool, err error)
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

// RecordDeliveryAndEnqueue deduplicates X-GitHub-Delivery and atomically writes
// the domain event into outbox_events in a single Postgres transaction.
func (s *Store) RecordDeliveryAndEnqueue(ctx context.Context, evt WebhookEvent) (bool, error) {
	if s.db == nil {
		return false, errors.New("database is not configured")
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()

	var tenantID, repoID string
	err = tx.QueryRowContext(ctx, `
		SELECT tenant_id::text, id::text
		FROM repositories
		WHERE external_repo_id = $1 AND status = 'ACTIVE'
		LIMIT 1`,
		evt.ExternalRepoID,
	).Scan(&tenantID, &repoID)
	if errors.Is(err, sql.ErrNoRows) {
		// Unregistered repo: record delivery for idempotency and ignore safely.
		res, execErr := tx.ExecContext(ctx, `
			INSERT INTO webhook_deliveries (delivery_id, event_name)
			VALUES ($1, $2)
			ON CONFLICT (delivery_id) DO NOTHING`,
			evt.DeliveryID, evt.GitHubEvent,
		)
		if execErr != nil {
			return false, execErr
		}
		rows, _ := res.RowsAffected()
		if err := tx.Commit(); err != nil {
			return false, err
		}
		return rows == 0, nil
	}
	if err != nil {
		return false, err
	}

	res, err := tx.ExecContext(ctx, `
		INSERT INTO webhook_deliveries (delivery_id, event_name, tenant_id)
		VALUES ($1, $2, $3)
		ON CONFLICT (delivery_id) DO NOTHING`,
		evt.DeliveryID, evt.GitHubEvent, tenantID,
	)
	if err != nil {
		return false, err
	}
	rows, _ := res.RowsAffected()
	if rows == 0 {
		_ = tx.Commit()
		return true, nil
	}

	if err := writeRepoOutbox(ctx, tx, tenantID, repoID, evt); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return false, nil
}

func writeRepoOutbox(ctx context.Context, tx *sql.Tx, tenantID, repoID string, evt WebhookEvent) error {
	eventID, err := newUUIDv4()
	if err != nil {
		return err
	}
	correlationID, err := newUUIDv4()
	if err != nil {
		return err
	}

	inner, err := proto.Marshal(&eventsv1.RepositoryEvent{
		RepositoryId:      repoID,
		FullName:          evt.FullName,
		DefaultBranch:     evt.DefaultBranch,
		BaseSha:           evt.BaseSHA,
		HeadSha:           evt.HeadSHA,
		PullRequestNumber: evt.PullRequestNumber,
	})
	if err != nil {
		return err
	}

	envelope, err := proto.Marshal(&eventsv1.EventEnvelope{
		EventId:           eventID,
		EventType:         evt.DomainEventType,
		SchemaVersion:     eventSchemaVersion,
		TenantId:          tenantID,
		RepositoryId:      repoID,
		AggregateType:     "repository",
		AggregateId:       repoID,
		AggregateRevision: 1,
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
		eventID, evt.DomainEventType, eventSchemaVersion, repoEventsTopic, tenantID+":"+repoID,
		tenantID, repoID, "repository", repoID,
		1, correlationID, "", envelope,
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
