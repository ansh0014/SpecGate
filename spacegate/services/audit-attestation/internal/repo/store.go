package repo

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/specgate/specgate/shared/go/config"
	auditv1 "github.com/specgate/specgate/shared/go/gen/audit/v1"
	commonv1 "github.com/specgate/specgate/shared/go/gen/common/v1"
)

const (
	connMaxLifetime  = 30 * time.Minute
	defaultAuditSize = 50
	maxAuditSize     = 200
)

var ErrNotFound = errors.New("attestation not found")

type SaveAttestationInput struct {
	TenantID       string
	RepositoryID   string
	ScorecardID    string
	Actor          string
	BaseSHA        string
	HeadSHA        string
	PolicyTreeHash string
	ContractHash   string
	DiffHash       string
	Verdict        string
	SigningKeyID   string
	SignatureB64   string
	StatementJSON  []byte
}

type Repository interface {
	SaveAttestation(ctx context.Context, in SaveAttestationInput) (*auditv1.Attestation, error)
	LatestAttestation(ctx context.Context, tenantID, repositoryID, headSHA string) (*auditv1.Attestation, error)
	ListAuditTrail(ctx context.Context, tenantID, repositoryID string, limit int) ([]*auditv1.AuditEntry, error)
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

func (s *Store) SaveAttestation(ctx context.Context, in SaveAttestationInput) (*auditv1.Attestation, error) {
	if s.db == nil {
		return nil, errors.New("database is not configured")
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	scorecardID := in.ScorecardID
	if scorecardID == "" {
		err = tx.QueryRowContext(ctx, `
			SELECT id::text FROM scorecards
			WHERE tenant_id = $1 AND repository_id = $2 AND head_sha = $3
			ORDER BY verified_at DESC LIMIT 1`,
			in.TenantID, in.RepositoryID, in.HeadSHA,
		).Scan(&scorecardID)
		if err != nil {
			return nil, fmt.Errorf("lookup scorecard for attestation: %w", err)
		}
	}

	var (
		attestationID string
		createdAt     time.Time
	)
	err = tx.QueryRowContext(ctx, `
		INSERT INTO attestations (
			tenant_id, repository_id, scorecard_id, base_sha, head_sha,
			policy_tree_hash, contract_hash, diff_hash, verdict,
			signing_key_id, signature_b64, statement
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12::jsonb)
		RETURNING id::text, created_at`,
		in.TenantID, in.RepositoryID, scorecardID, in.BaseSHA, in.HeadSHA,
		in.PolicyTreeHash, in.ContractHash, in.DiffHash, in.Verdict,
		in.SigningKeyID, in.SignatureB64, string(in.StatementJSON),
	).Scan(&attestationID, &createdAt)
	if err != nil {
		return nil, err
	}

	details, err := json.Marshal(map[string]string{
		"headSha":      in.HeadSHA,
		"verdict":      in.Verdict,
		"signingKeyId": in.SigningKeyID,
	})
	if err != nil {
		return nil, err
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO audit_log (tenant_id, repository_id, actor, action, resource_type, resource_id, details)
		VALUES ($1, $2, $3, 'ATTESTATION_SIGNED', 'attestation', $4, $5::jsonb)`,
		in.TenantID, in.RepositoryID, in.Actor, attestationID, string(details),
	)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	return &auditv1.Attestation{
		Id:             attestationID,
		TenantId:       in.TenantID,
		RepositoryId:   in.RepositoryID,
		BaseSha:        in.BaseSHA,
		HeadSha:        in.HeadSHA,
		PolicyTreeHash: in.PolicyTreeHash,
		ContractHash:   in.ContractHash,
		DiffHash:       in.DiffHash,
		Verdict:        toProtoVerdict(in.Verdict),
		SigningKeyId:   in.SigningKeyID,
		SignatureB64:   in.SignatureB64,
		StatementJson:  in.StatementJSON,
		CreatedAt:      timestamppb.New(createdAt.UTC()),
	}, nil
}

func (s *Store) LatestAttestation(ctx context.Context, tenantID, repositoryID, headSHA string) (*auditv1.Attestation, error) {
	if s.db == nil {
		return nil, errors.New("database is not configured")
	}

	var (
		att       auditv1.Attestation
		verdict   string
		statement []byte
		createdAt time.Time
	)
	err := s.db.QueryRowContext(ctx, `
		SELECT id::text, tenant_id::text, repository_id::text, base_sha, head_sha,
		       policy_tree_hash, contract_hash, diff_hash, verdict,
		       signing_key_id, signature_b64, statement, created_at
		FROM attestations
		WHERE tenant_id = $1 AND repository_id = $2 AND head_sha = $3
		ORDER BY created_at DESC
		LIMIT 1`,
		tenantID, repositoryID, headSHA,
	).Scan(
		&att.Id, &att.TenantId, &att.RepositoryId, &att.BaseSha, &att.HeadSha,
		&att.PolicyTreeHash, &att.ContractHash, &att.DiffHash, &verdict,
		&att.SigningKeyId, &att.SignatureB64, &statement, &createdAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	att.Verdict = toProtoVerdict(verdict)
	att.StatementJson = statement
	att.CreatedAt = timestamppb.New(createdAt.UTC())
	return &att, nil
}

func (s *Store) ListAuditTrail(ctx context.Context, tenantID, repositoryID string, limit int) ([]*auditv1.AuditEntry, error) {
	if s.db == nil {
		return nil, errors.New("database is not configured")
	}
	if limit <= 0 {
		limit = defaultAuditSize
	}
	if limit > maxAuditSize {
		limit = maxAuditSize
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT id::text, actor, action, resource_type, resource_id, details, created_at
		FROM audit_log
		WHERE tenant_id = $1 AND ($2 = '' OR repository_id::text = $2)
		ORDER BY created_at DESC
		LIMIT $3`,
		tenantID, repositoryID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	entries := []*auditv1.AuditEntry{}
	for rows.Next() {
		var (
			entry     auditv1.AuditEntry
			details   []byte
			createdAt time.Time
		)
		if err := rows.Scan(&entry.Id, &entry.Actor, &entry.Action, &entry.ResourceType, &entry.ResourceId, &details, &createdAt); err != nil {
			return nil, err
		}
		entry.DetailsJson = details
		entry.CreatedAt = timestamppb.New(createdAt.UTC())
		entries = append(entries, &entry)
	}
	return entries, rows.Err()
}

func toProtoVerdict(v string) commonv1.Verdict {
	if val, ok := commonv1.Verdict_value["VERDICT_"+v]; ok {
		return commonv1.Verdict(val)
	}
	return commonv1.Verdict_VERDICT_UNSPECIFIED
}
