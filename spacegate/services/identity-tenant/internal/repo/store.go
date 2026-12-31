package repo

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/specgate/specgate/shared/go/config"
	commonv1 "github.com/specgate/specgate/shared/go/gen/common/v1"
)

const (
	connMaxLifetime            = 30 * time.Minute
	defaultMaxRequestsPerMin   = 120
	defaultMaxRepos            = 100
	defaultMaxEmbeddingJobsDay = 1000
)

type Quota struct {
	MaxRequestsPerMin   uint32
	MaxRepos            uint32
	MaxEmbeddingJobsDay uint32
}

// Repository defines persistence operations needed by IdentityService.
type Repository interface {
	ValidateAPIKey(ctx context.Context, rawKey string) (*commonv1.TenantContext, bool, error)
	GetQuota(ctx context.Context, tenantID string) (Quota, error)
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

// HashAPIKey produces the SHA-256 hex digest stored in api_keys.key_hash.
func HashAPIKey(rawKey string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(rawKey)))
	return hex.EncodeToString(sum[:])
}

func (s *Store) ValidateAPIKey(ctx context.Context, rawKey string) (*commonv1.TenantContext, bool, error) {
	if s.db == nil {
		return nil, false, errors.New("database is not configured")
	}
	if strings.TrimSpace(rawKey) == "" {
		return nil, false, nil
	}

	keyHash := HashAPIKey(rawKey)
	var (
		tenantID   string
		orgID      string
		keyPrefix  string
		scopesText string
	)
	err := s.db.QueryRowContext(ctx, `
		SELECT k.tenant_id::text, t.org_id::text, k.key_prefix, array_to_string(k.scopes, ',')
		FROM api_keys k
		JOIN tenants t ON t.id = k.tenant_id
		WHERE k.key_hash = $1
		  AND t.status = 'ACTIVE'
		  AND k.revoked_at IS NULL
		  AND (k.expires_at IS NULL OR k.expires_at > NOW())`,
		keyHash,
	).Scan(&tenantID, &orgID, &keyPrefix, &scopesText)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}

	scopes := []string{}
	for _, part := range strings.Split(scopesText, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			scopes = append(scopes, trimmed)
		}
	}

	return &commonv1.TenantContext{
		TenantId: tenantID,
		OrgId:    orgID,
		Actor:    "apikey:" + keyPrefix,
		Scopes:   scopes,
	}, true, nil
}

func (s *Store) GetQuota(ctx context.Context, tenantID string) (Quota, error) {
	defaults := Quota{
		MaxRequestsPerMin:   defaultMaxRequestsPerMin,
		MaxRepos:            defaultMaxRepos,
		MaxEmbeddingJobsDay: defaultMaxEmbeddingJobsDay,
	}
	if s.db == nil || strings.TrimSpace(tenantID) == "" {
		return defaults, nil
	}

	var maxReq, maxRepos, maxEmbed uint32
	err := s.db.QueryRowContext(ctx, `
		SELECT max_requests_per_min, max_repos, max_embedding_jobs_day
		FROM tenant_quotas
		WHERE tenant_id = $1`,
		tenantID,
	).Scan(&maxReq, &maxRepos, &maxEmbed)
	if errors.Is(err, sql.ErrNoRows) {
		return defaults, nil
	}
	if err != nil {
		return Quota{}, err
	}

	return Quota{
		MaxRequestsPerMin:   maxReq,
		MaxRepos:            maxRepos,
		MaxEmbeddingJobsDay: maxEmbed,
	}, nil
}
