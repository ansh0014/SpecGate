package types

type Violation struct {
	RuleID   string `json:"ruleId"`
	Severity string `json:"severity"`
	File     string `json:"file"`
	Line     int    `json:"line,omitempty"`
	Message  string `json:"message"`
}

type ACEvidence struct {
	CriterionID string `json:"criterionId"`
	Evidence    string `json:"evidence"`
}

type Scorecard struct {
	TenantID         string       `json:"tenantId,omitempty"`
	RepositoryID     string       `json:"repositoryId"`
	Verdict          string       `json:"verdict"`
	Mode             string       `json:"mode"`
	PolicyRevision   uint64       `json:"policyRevision"`
	PolicyTreeHash   string       `json:"policyTreeHash"`
	PolicyModified   bool         `json:"policyModified"`
	ContractHash     string       `json:"contractHash"`
	BaseSHA          string       `json:"baseSha"`
	HeadSHA          string       `json:"headSha"`
	PRURL            string       `json:"prUrl,omitempty"`
	DiffHash         string       `json:"diffHash"`
	Engine           string       `json:"engine"`
	VerifierVersion  string       `json:"verifierVersion"`
	RulesEvaluated   int          `json:"rulesEvaluated"`
	CriticalFailures int          `json:"criticalFailures"`
	Warnings         int          `json:"warnings"`
	Violations       []Violation  `json:"violations"`
	ACEvidence       []ACEvidence `json:"acEvidence"`
	VerifiedAt       string       `json:"verifiedAt"`
}

type VerifyRequest struct {
	TenantID        string            `json:"tenantId,omitempty"`
	Contract        ContextContract   `json:"contract"`
	UnifiedDiff     string            `json:"unifiedDiff"`
	BaseSHA         string            `json:"baseSha"`
	HeadSHA         string            `json:"headSha"`
	PRURL           string            `json:"prUrl,omitempty"`
	Mode            string            `json:"mode,omitempty"`
	VerifierVersion string            `json:"verifierVersion,omitempty"`
	ACEvidence      []ACEvidence      `json:"acEvidence,omitempty"`
	Files           map[string]string `json:"files,omitempty"`
}
