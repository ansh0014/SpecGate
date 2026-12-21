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
	IssueKey         string       `json:"issueKey"`
	Verdict          string       `json:"verdict"`
	ContractHash     string       `json:"contractHash"`
	CommitSHA        string       `json:"commitSha"`
	PRURL            string       `json:"prUrl,omitempty"`
	DiffHash         string       `json:"diffHash"`
	Engine           string       `json:"engine"`
	RulesEvaluated   int          `json:"rulesEvaluated"`
	CriticalFailures int          `json:"criticalFailures"`
	Warnings         int          `json:"warnings"`
	Violations       []Violation  `json:"violations"`
	ACEvidence       []ACEvidence `json:"acEvidence"`
	VerifiedAt       string       `json:"verifiedAt"`
}

type VerifyRequest struct {
	TenantID    string            `json:"tenantId,omitempty"`
	Contract    ContextContract   `json:"contract"`
	UnifiedDiff string            `json:"unifiedDiff"`
	CommitSHA   string            `json:"commitSha"`
	PRURL       string            `json:"prUrl,omitempty"`
	ACEvidence  []ACEvidence      `json:"acEvidence,omitempty"`
	Files       map[string]string `json:"files,omitempty"`
}
