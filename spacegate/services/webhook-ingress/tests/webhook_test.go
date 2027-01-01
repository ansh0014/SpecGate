package tests

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/specgate/specgate/services/webhook-ingress/internal/repo"
	"github.com/specgate/specgate/services/webhook-ingress/internal/server"
)

type inMemoryWebhookRepo struct {
	mu         sync.Mutex
	deliveries map[string]bool
	events     []repo.WebhookEvent
}

func (m *inMemoryWebhookRepo) RecordDeliveryAndEnqueue(_ context.Context, evt repo.WebhookEvent) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.deliveries == nil {
		m.deliveries = make(map[string]bool)
	}
	if m.deliveries[evt.DeliveryID] {
		return true, nil
	}
	m.deliveries[evt.DeliveryID] = true
	m.events = append(m.events, evt)
	return false, nil
}

func (m *inMemoryWebhookRepo) Health(_ context.Context) error { return nil }
func (m *inMemoryWebhookRepo) Close() error                   { return nil }

func signGitHub(secret string, payload []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(payload)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func TestWebhookHMACVerificationAndDeliveryDedup(t *testing.T) {
	const secret = "gh-webhook-secret"
	memRepo := &inMemoryWebhookRepo{}
	handler := server.NewHandler(secret, memRepo)

	payload := []byte(`{
		"action": "opened",
		"repository": {"id": 42, "full_name": "org/specgate", "default_branch": "main"},
		"pull_request": {"number": 7, "base": {"sha": "aaa"}, "head": {"sha": "bbb"}}
	}`)

	// 1. Bad signature -> 401
	badReq := httptest.NewRequest(http.MethodPost, "/webhooks/github", bytes.NewReader(payload))
	badReq.Header.Set("X-GitHub-Delivery", "deliv-1")
	badReq.Header.Set("X-GitHub-Event", "pull_request")
	badReq.Header.Set("X-Hub-Signature-256", "sha256=deadbeef")
	badRec := httptest.NewRecorder()
	handler.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bad signature, got %d", badRec.Code)
	}

	// 2. Valid signature -> 202 Accepted and event enqueued
	okReq := httptest.NewRequest(http.MethodPost, "/webhooks/github", bytes.NewReader(payload))
	okReq.Header.Set("X-GitHub-Delivery", "deliv-1")
	okReq.Header.Set("X-GitHub-Event", "pull_request")
	okReq.Header.Set("X-Hub-Signature-256", signGitHub(secret, payload))
	okRec := httptest.NewRecorder()
	handler.ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusAccepted {
		t.Fatalf("expected 202 Accepted, got %d %s", okRec.Code, okRec.Body.String())
	}

	// 3. Duplicate delivery -> 200 OK and NOT enqueued twice
	dupReq := httptest.NewRequest(http.MethodPost, "/webhooks/github", bytes.NewReader(payload))
	dupReq.Header.Set("X-GitHub-Delivery", "deliv-1")
	dupReq.Header.Set("X-GitHub-Event", "pull_request")
	dupReq.Header.Set("X-Hub-Signature-256", signGitHub(secret, payload))
	dupRec := httptest.NewRecorder()
	handler.ServeHTTP(dupRec, dupReq)
	if dupRec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on duplicate delivery, got %d", dupRec.Code)
	}
	if len(memRepo.events) != 1 || memRepo.events[0].DomainEventType != "PullRequestOpened" {
		t.Fatalf("expected exactly 1 PullRequestOpened event, got %+v", memRepo.events)
	}
}
