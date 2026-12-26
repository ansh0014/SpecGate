package types

type SpecNode struct {
	ID           string         `json:"id"`
	TenantID     string         `json:"tenantId"`
	RepositoryID string         `json:"repositoryId"`
	NodeType     string         `json:"nodeType"` 
	Ref          string         `json:"ref"`
	Status       string         `json:"status"` 
	Revision     uint64         `json:"revision"`
	Payload      map[string]any `json:"payload"`
	ExpiresAt    string         `json:"expiresAt,omitempty"`
	CreatedAt    string         `json:"createdAt"`
	UpdatedAt    string         `json:"updatedAt"`
}

type SpecEdge struct {
	ID         string `json:"id"`
	TenantID   string `json:"tenantId"`
	FromNodeID string `json:"fromNodeId"`
	ToNodeID   string `json:"toNodeId"`
	EdgeType   string `json:"edgeType"` 
	CreatedAt  string `json:"createdAt"`
}
