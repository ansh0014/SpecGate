package repo

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/specgate/specgate/services/verifier/internal/types"
)

func (s *Store) SaveScorecard(ctx context.Context, tenantID string, card types.Scorecard) error {
	if s.DB == nil {
		return nil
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
	_, err = s.DB.ExecContext(ctx, `
		INSERT INTO scorecards (tenant_id, issue_key, contract_hash, commit_sha, diff_hash,
		  pr_url, verdict, engine, rules_evaluated, critical_failures, warnings, payload, verified_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
		tenantID, card.IssueKey, card.ContractHash, card.CommitSHA, card.DiffHash,
		nullString(card.PRURL), card.Verdict, card.Engine, card.RulesEvaluated,
		card.CriticalFailures, card.Warnings, payload, verifiedAt)
	return err
}

func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}
