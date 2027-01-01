package graph

import (
	"encoding/json"
	"sort"
	"strings"
	"time"

	commonv1 "github.com/specgate/specgate/shared/go/gen/common/v1"
)

type Node struct {
	ID        string
	NodeType  string
	Ref       string
	Status    string
	Revision  uint64
	Payload   []byte
	ExpiresAt *time.Time
}

type Edge struct {
	ID         string
	FromNodeID string
	ToNodeID   string
	EdgeType   string
}

type rulePayload struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	Pattern    string `json:"pattern"`
	Severity   string `json:"severity"`
	SourceTier uint32 `json:"sourceTier"`
	SourceRef  string `json:"sourceRef"`
	Rationale  string `json:"rationale"`
}

// DetectCycle returns true if adding fromID -> toID of a DAG edge type
// (SUPERSEDES or DEPENDS_ON) would introduce a cycle.
func DetectCycle(edges []Edge, fromID, toID, edgeType string) bool {
	if fromID == toID {
		return true
	}
	if edgeType != "SUPERSEDES" && edgeType != "DEPENDS_ON" {
		return false
	}

	adj := make(map[string][]string)
	for _, e := range edges {
		if e.EdgeType == edgeType {
			adj[e.FromNodeID] = append(adj[e.FromNodeID], e.ToNodeID)
		}
	}

	// BFS from toID: if we can already reach fromID, adding fromID->toID forms a cycle.
	visited := map[string]bool{toID: true}
	queue := []string{toID}
	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]
		for _, next := range adj[curr] {
			if next == fromID {
				return true
			}
			if !visited[next] {
				visited[next] = true
				queue = append(queue, next)
			}
		}
	}
	return false
}

// ResolveActiveRules performs deterministic GraphRAG resolution:
//  1. Excludes all nodes transitively superseded via SUPERSEDES edges or expired.
//  2. Expands requested module scopes transitively across DEPENDS_ON edges.
//  3. Returns global RULE nodes plus RULE nodes linked via APPLIES_TO to the expanded scope.
func ResolveActiveRules(nodes []Node, edges []Edge, scope []string, now time.Time) []*commonv1.GuardrailRule {
	nodeByID := make(map[string]Node, len(nodes))
	for _, n := range nodes {
		nodeByID[n.ID] = n
	}

	superseded := findSupersededNodes(nodes, edges)
	allowedScopeNodes := expandScopeNodes(nodes, edges, scope)

	appliesToTargets := make(map[string][]string)
	for _, e := range edges {
		if e.EdgeType == "APPLIES_TO" {
			appliesToTargets[e.FromNodeID] = append(appliesToTargets[e.FromNodeID], e.ToNodeID)
		}
	}

	rules := make([]*commonv1.GuardrailRule, 0)
	for _, n := range nodes {
		if n.NodeType != "RULE" || n.Status != "ACTIVE" || superseded[n.ID] {
			continue
		}
		if n.ExpiresAt != nil && !now.Before(*n.ExpiresAt) {
			continue
		}

		targets := appliesToTargets[n.ID]
		if len(scope) > 0 && len(targets) > 0 && !matchesScope(targets, allowedScopeNodes, nodeByID, scope) {
			continue
		}

		rule, ok := parseRuleNode(n)
		if ok {
			rules = append(rules, rule)
		}
	}

	sort.Slice(rules, func(i, j int) bool {
		if rules[i].GetSourceTier() != rules[j].GetSourceTier() {
			return rules[i].GetSourceTier() < rules[j].GetSourceTier()
		}
		return rules[i].GetId() < rules[j].GetId()
	})
	return rules
}

func findSupersededNodes(nodes []Node, edges []Edge) map[string]bool {
	superseded := make(map[string]bool)
	for _, n := range nodes {
		if n.Status == "SUPERSEDED" {
			superseded[n.ID] = true
		}
	}

	adj := make(map[string][]string)
	for _, e := range edges {
		if e.EdgeType == "SUPERSEDES" {
			adj[e.FromNodeID] = append(adj[e.FromNodeID], e.ToNodeID)
			superseded[e.ToNodeID] = true
		}
	}

	// Transitively mark anything superseded by a superseded node as well.
	queue := make([]string, 0, len(superseded))
	for id := range superseded {
		queue = append(queue, id)
	}
	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]
		for _, target := range adj[curr] {
			if !superseded[target] {
				superseded[target] = true
				queue = append(queue, target)
			}
		}
	}
	return superseded
}

func expandScopeNodes(nodes []Node, edges []Edge, scope []string) map[string]bool {
	if len(scope) == 0 {
		return nil
	}

	scopeSet := make(map[string]bool, len(scope))
	for _, s := range scope {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			scopeSet[trimmed] = true
		}
	}

	expanded := make(map[string]bool)
	queue := make([]string, 0)
	for _, n := range nodes {
		if scopeSet[n.Ref] || scopeSet[n.ID] {
			expanded[n.ID] = true
			queue = append(queue, n.ID)
		}
	}

	depAdj := make(map[string][]string)
	for _, e := range edges {
		if e.EdgeType == "DEPENDS_ON" {
			depAdj[e.FromNodeID] = append(depAdj[e.FromNodeID], e.ToNodeID)
		}
	}

	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]
		for _, dep := range depAdj[curr] {
			if !expanded[dep] {
				expanded[dep] = true
				queue = append(queue, dep)
			}
		}
	}
	return expanded
}

func matchesScope(targets []string, expanded map[string]bool, nodeByID map[string]Node, rawScope []string) bool {
	for _, targetID := range targets {
		if expanded[targetID] {
			return true
		}
		if targetNode, ok := nodeByID[targetID]; ok {
			for _, s := range rawScope {
				if strings.HasPrefix(s, targetNode.Ref) || strings.HasPrefix(targetNode.Ref, s) {
					return true
				}
			}
		}
	}
	return false
}

func parseRuleNode(n Node) (*commonv1.GuardrailRule, bool) {
	var p rulePayload
	if err := json.Unmarshal(n.Payload, &p); err != nil || p.Pattern == "" {
		return nil, false
	}
	id := p.ID
	if id == "" {
		id = n.Ref
	}
	sourceRef := p.SourceRef
	if sourceRef == "" {
		sourceRef = n.Ref
	}
	tier := p.SourceTier
	if tier == 0 {
		tier = 1
	}

	ruleType := commonv1.RuleType_RULE_TYPE_UNSPECIFIED
	if val, ok := commonv1.RuleType_value["RULE_TYPE_"+p.Type]; ok {
		ruleType = commonv1.RuleType(val)
	}
	severity := commonv1.Severity_SEVERITY_CRITICAL
	if val, ok := commonv1.Severity_value["SEVERITY_"+p.Severity]; ok {
		severity = commonv1.Severity(val)
	}

	return &commonv1.GuardrailRule{
		Id:         id,
		Type:       ruleType,
		Pattern:    p.Pattern,
		Severity:   severity,
		SourceTier: tier,
		SourceRef:  sourceRef,
		Rationale:  p.Rationale,
	}, true
}
