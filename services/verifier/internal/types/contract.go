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

type AcceptanceCriterion struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	SourceRef   string `json:"sourceRef,omitempty"`
}

type ContextContract struct {
	IssueKey           string                `json:"issueKey"`
	ContractHash       string                `json:"contractHash"`
	SourceFingerprint  string                `json:"sourceFingerprint"`
	Status             string                `json:"status"`
	Guardrails         []GuardrailRule       `json:"guardrails"`
	AcceptanceCriteria []AcceptanceCriterion `json:"acceptanceCriteria"`
	CompiledAt         string                `json:"compiledAt"`
}
