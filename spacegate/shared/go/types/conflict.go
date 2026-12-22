package types

type ContextConflict struct {
	ID           string   `json:"id"`
	TenantID     string   `json:"tenantId"`
	RepositoryID string   `json:"repositoryId"`
	Details      string   `json:"details"`
	Status       string   `json:"status"`
	SourceRefs   []string `json:"sourceRefs"`
	Resolution   string   `json:"resolution,omitempty"`
	ResolvedBy   string   `json:"resolvedBy,omitempty"`
	CreatedAt    string   `json:"createdAt"`
	ResolvedAt   string   `json:"resolvedAt,omitempty"`
}
