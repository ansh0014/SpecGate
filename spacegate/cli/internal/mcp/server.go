package mcp

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/specgate/specgate/cli/internal/git"
	"github.com/specgate/specgate/cli/internal/localdb"
	"github.com/specgate/specgate/cli/internal/policy"
	"github.com/specgate/specgate/shared/go/engine"
	"github.com/specgate/specgate/shared/go/types"
)

const (
	mcpProtocolVersion = "2024-11-05"
	maxScannerBytes    = 8 << 20
	mcpMaxViolations   = 100
	defaultLessonLimit = 5
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type Server struct {
	repoRoot string
	version  string
}

func NewServer(repoRoot, version string) *Server {
	return &Server{repoRoot: repoRoot, version: version}
}

// Serve runs a newline-delimited JSON-RPC 2.0 MCP loop reading from in and writing to out.
// All diagnostic logs go strictly to stderr so stdout carries only valid JSON-RPC frames.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 64*1024), maxScannerBytes)
	encoder := json.NewEncoder(out)

	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}

		var req rpcRequest
		if err := json.Unmarshal(line, &req); err != nil {
			_ = encoder.Encode(rpcResponse{JSONRPC: "2.0", Error: &rpcError{Code: -32700, Message: "parse error"}})
			continue
		}

		// Notifications (no ID) require no response.
		if len(req.ID) == 0 || string(req.ID) == "null" {
			continue
		}

		resp := s.handle(ctx, req)
		if err := encoder.Encode(resp); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func (s *Server) handle(ctx context.Context, req rpcRequest) rpcResponse {
	switch req.Method {
	case "initialize":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": mcpProtocolVersion,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]string{"name": "specgate", "version": s.version},
			},
		}

	case "tools/list":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"tools": []map[string]any{
					{
						"name":        "get_context_contract",
						"description": "Compile and return the repository Context Contract (.specgate/rules.md + exceptions).",
						"inputSchema": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"baseRef": map[string]string{"type": "string", "description": "Optional Git base ref (e.g. origin/main)"},
							},
						},
					},
					{
						"name":        "verify_diff_against_contract",
						"description": "Deterministically verify a unified Git diff against the repository Context Contract.",
						"inputSchema": map[string]any{
							"type":     "object",
							"required": []string{"unifiedDiff"},
							"properties": map[string]any{
								"unifiedDiff": map[string]string{"type": "string", "description": "Unified git diff output"},
								"baseRef":     map[string]string{"type": "string", "description": "Optional trusted base Git ref"},
							},
						},
					},
					{
						"name":        "flag_context_conflict",
						"description": "Record a discovered specification conflict into .specgate/conflicts.json and queue it for sync.",
						"inputSchema": map[string]any{
							"type":     "object",
							"required": []string{"details"},
							"properties": map[string]any{
								"details": map[string]string{"type": "string", "description": "Description of the contradiction"},
							},
						},
					},
					{
						"name":        "search_engineering_lessons",
						"description": "Search local FTS5 advisory engineering lessons in .specgate/local.db.",
						"inputSchema": map[string]any{
							"type":     "object",
							"required": []string{"query"},
							"properties": map[string]any{
								"query": map[string]string{"type": "string", "description": "Full-text search query"},
								"limit": map[string]string{"type": "integer", "description": "Max lessons to return (default 5)"},
							},
						},
					},
				},
			},
		}

	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32602, Message: "invalid params"}}
		}
		result, err := s.callTool(ctx, params.Name, params.Arguments)
		if err != nil {
			return rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32000, Message: err.Error()}}
		}
		encoded, _ := json.Marshal(result)
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"content": []map[string]string{{"type": "text", "text": string(encoded)}},
			},
		}

	default:
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32601, Message: "method not found"}}
	}
}

func (s *Server) callTool(ctx context.Context, name string, rawArgs json.RawMessage) (any, error) {
	repoID := filepath.Base(s.repoRoot)
	switch name {
	case "get_context_contract":
		var args struct {
			BaseRef string `json:"baseRef"`
		}
		_ = json.Unmarshal(rawArgs, &args)
		contract, err := policy.LoadFromRef(ctx, s.repoRoot, repoID, args.BaseRef)
		if err != nil {
			return nil, err
		}
		if store, dbErr := localdb.Open(ctx, localdb.DefaultPath(s.repoRoot)); dbErr == nil {
			_ = store.SaveContract(ctx, repoID, contract)
			_ = store.Close()
		}
		return contract, nil

	case "verify_diff_against_contract":
		var args struct {
			UnifiedDiff string `json:"unifiedDiff"`
			BaseRef     string `json:"baseRef"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil || args.UnifiedDiff == "" {
			return nil, fmt.Errorf("unifiedDiff is required")
		}
		contract, err := policy.LoadFromRef(ctx, s.repoRoot, repoID, args.BaseRef)
		if err != nil {
			return nil, err
		}
		parsedDiff, err := engine.ParseUnifiedDiff(args.UnifiedDiff)
		if err != nil {
			return nil, err
		}
		goFiles := loadGoFiles(s.repoRoot, parsedDiff.Files)
		inputResult, err := engine.RunInputGuardrails(contract, parsedDiff, time.Now().UTC())
		if err != nil {
			return nil, err
		}
		violations, err := engine.RunOutputGuardrails(ctx, contract, parsedDiff, goFiles, inputResult, mcpMaxViolations)
		if err != nil {
			return nil, err
		}
		critical, warnings := 0, 0
		for _, v := range violations {
			if v.Severity == "CRITICAL" {
				critical++
			} else {
				warnings++
			}
		}
		verdict := "PASS"
		if critical > 0 {
			verdict = "FAIL"
		}
		diffSum := sha256.Sum256([]byte(args.UnifiedDiff))
		headSHA, _ := git.ResolveRef(ctx, s.repoRoot, "HEAD")
		card := types.Scorecard{
			RepositoryID: repoID, Verdict: verdict, Mode: "OFFLINE_CACHED",
			PolicyRevision: contract.PolicyRevision, PolicyTreeHash: contract.PolicyTreeHash,
			PolicyModified: inputResult.PolicyModified, ContractHash: contract.ContractHash,
			BaseSHA: args.BaseRef, HeadSHA: headSHA, DiffHash: hex.EncodeToString(diffSum[:]),
			Engine: "cli-local", VerifierVersion: s.version, RulesEvaluated: len(contract.Guardrails),
			CriticalFailures: critical, Warnings: warnings, Violations: violations,
			ACEvidence: []types.ACEvidence{}, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano),
		}
		if store, dbErr := localdb.Open(ctx, localdb.DefaultPath(s.repoRoot)); dbErr == nil {
			_ = store.SaveContract(ctx, repoID, contract)
			_ = store.EnqueueSync(ctx, "scorecard", card)
			_ = store.Close()
		}
		return card, nil

	case "flag_context_conflict":
		var args struct {
			Details string `json:"details"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil || args.Details == "" {
			return nil, fmt.Errorf("details is required")
		}
		conflictPath := filepath.Join(s.repoRoot, ".specgate", "conflicts.json")
		var existing []types.ContextConflict
		if data, err := os.ReadFile(conflictPath); err == nil {
			_ = json.Unmarshal(data, &existing)
		}
		idSum := sha256.Sum256([]byte(args.Details + time.Now().UTC().String()))
		conflict := types.ContextConflict{
			ID:           hex.EncodeToString(idSum[:])[:12],
			RepositoryID: repoID,
			Details:      args.Details,
			Status:       "OPEN",
			SourceRefs:   []string{},
			CreatedAt:    time.Now().UTC().Format(time.RFC3339),
		}
		existing = append(existing, conflict)
		encoded, err := json.MarshalIndent(existing, "", "  ")
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(conflictPath, encoded, 0o644); err != nil {
			return nil, err
		}
		if store, dbErr := localdb.Open(ctx, localdb.DefaultPath(s.repoRoot)); dbErr == nil {
			_ = store.EnqueueSync(ctx, "conflict", conflict)
			_ = store.Close()
		}
		return conflict, nil

	case "search_engineering_lessons":
		var args struct {
			Query string `json:"query"`
			Limit int    `json:"limit"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil || args.Query == "" {
			return nil, fmt.Errorf("query is required")
		}
		if args.Limit < 1 {
			args.Limit = defaultLessonLimit
		}
		store, err := localdb.Open(ctx, localdb.DefaultPath(s.repoRoot))
		if err != nil {
			return nil, err
		}
		defer func() { _ = store.Close() }()
		return store.SearchLessons(ctx, args.Query, args.Limit)

	default:
		return nil, fmt.Errorf("unknown tool %q", name)
	}
}

func loadGoFiles(repoRoot string, files []string) map[string]string {
	loaded := make(map[string]string)
	for _, rel := range files {
		if filepath.Ext(rel) != ".go" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(repoRoot, filepath.FromSlash(rel)))
		if err == nil {
			loaded[rel] = string(data)
		}
	}
	return loaded
}
