package repo

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/specgate/specgate/shared/go/types"
)

func (s *Store) SaveScorecard(ctx context.Context, tenantID string, card types.Scorecard) error {
	if s.DB == nil {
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
	_, err = s.DB.ExecContext(ctx, `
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

func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}
