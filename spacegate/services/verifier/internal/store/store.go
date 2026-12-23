package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/specgate/specgate/shared/go/config"
	"github.com/specgate/specgate/shared/go/types"
)

const connMaxLifetime = 30 * time.Minute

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

	_, err = s.db.ExecContext(ctx, `
		INSERT INTO scorecards (
			tenant_id, repository_id, policy_revision, policy_tree_hash, policy_modified,
			contract_hash, base_sha, head_sha, pr_url, diff_hash, verdict, mode, engine,
			verifier_version, rules_evaluated, critical_failures, warnings, payload, verified_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)`,
		tenantID, card.RepositoryID, card.PolicyRevision, card.PolicyTreeHash, card.PolicyModified,
		card.ContractHash, card.BaseSHA, card.HeadSHA, nullString(card.PRURL), card.DiffHash,
		card.Verdict, card.Mode, card.Engine, card.VerifierVersion, card.RulesEvaluated,
		card.CriticalFailures, card.Warnings, payload, verifiedAt)
	return err
}

func nullString(value string) any {
	if value == "" {
		return nil
	}
	return value
}
