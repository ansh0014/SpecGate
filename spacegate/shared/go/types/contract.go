package types

type GuardrailRule struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	Pattern    string `json:"pattern"`
	Severity   string `json:"severity"`
	SourceTier int    `json:"sourceTier"`
	SourceRef  string `json:"sourceRef"`
	Rationale  string `json:"rationale,omitempty"`
}

type PolicyException struct {
	ID         string `json:"id"`
	RuleID     string `json:"ruleId"`
	PathGlob   string `json:"pathGlob"`
	Reason     string `json:"reason"`
	ApprovedBy string `json:"approvedBy"`
	ExpiresAt  string `json:"expiresAt"`
}

type AcceptanceCriterion struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	SourceRef   string `json:"sourceRef,omitempty"`
}

type AdvisoryLesson struct {
	ID         string  `json:"id"`
	SourceRef  string  `json:"sourceRef"`
	Summary    string  `json:"summary"`
	Similarity float64 `json:"similarity,omitempty"`
}

type ContextContract struct {
	TenantID           string                `json:"tenantId,omitempty"`
	RepositoryID       string                `json:"repositoryId"`
	Scope              []string              `json:"scope,omitempty"`
	PolicyRevision     uint64                `json:"policyRevision"`
	PolicyTreeHash     string                `json:"policyTreeHash"`
	ContractHash       string                `json:"contractHash"`
	SourceFingerprint  string                `json:"sourceFingerprint"`
	Status             string                `json:"status"`
	Guardrails         []GuardrailRule       `json:"guardrails"`
	Exceptions         []PolicyException     `json:"exceptions,omitempty"`
	AcceptanceCriteria []AcceptanceCriterion `json:"acceptanceCriteria"`
	AdvisoryLessons    []AdvisoryLesson      `json:"advisoryLessons,omitempty"`
	AdvisoryDegraded   bool                  `json:"advisoryDegraded,omitempty"`
	CompiledAt         string                `json:"compiledAt"`
}
