package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/specgate/specgate/services/webhook-ingress/internal/repo"
	"github.com/specgate/specgate/services/webhook-ingress/internal/verify"
)

const (
	maxWebhookBytes    = 5 << 20
	healthCheckTimeout = 2 * time.Second
)

type githubPayload struct {
	Action     string `json:"action"`
	Before     string `json:"before"`
	After      string `json:"after"`
	Repository struct {
		ID            int64  `json:"id"`
		FullName      string `json:"full_name"`
		DefaultBranch string `json:"default_branch"`
	} `json:"repository"`
	PullRequest struct {
		Number uint64 `json:"number"`
		Base   struct {
			SHA string `json:"sha"`
		} `json:"base"`
		Head struct {
			SHA string `json:"sha"`
		} `json:"head"`
	} `json:"pull_request"`
}

func NewHandler(webhookSecret string, store repo.Repository) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", handleHealth(store))
	mux.HandleFunc("POST /webhooks/github", handleGitHubWebhook(webhookSecret, store))
	return mux
}

func handleHealth(store repo.Repository) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), healthCheckTimeout)
		defer cancel()
		if err := store.Health(ctx); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}

func handleGitHubWebhook(secret string, store repo.Repository) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		deliveryID := strings.TrimSpace(r.Header.Get("X-GitHub-Delivery"))
		eventName := strings.TrimSpace(r.Header.Get("X-GitHub-Event"))
		sigHeader := strings.TrimSpace(r.Header.Get("X-Hub-Signature-256"))
		if deliveryID == "" || eventName == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"code": "INVALID_REQUEST", "message": "missing GitHub delivery or event headers"})
			return
		}

		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhookBytes))
		if err != nil {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"code": "PAYLOAD_TOO_LARGE", "message": "webhook body exceeds 5 MiB"})
			return
		}

		if !verify.GitHubSignature256(secret, body, sigHeader) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"code": "UNAUTHENTICATED", "message": "invalid X-Hub-Signature-256"})
			return
		}

		var parsed githubPayload
		if err := json.Unmarshal(body, &parsed); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"code": "INVALID_REQUEST", "message": "invalid JSON payload"})
			return
		}

		domainType, ok := mapDomainEventType(eventName, parsed.Action)
		if !ok {
			writeJSON(w, http.StatusOK, map[string]string{"status": "ignored", "event": eventName})
			return
		}

		evt := repo.WebhookEvent{
			DeliveryID:        deliveryID,
			GitHubEvent:       eventName,
			DomainEventType:   domainType,
			ExternalRepoID:    strconv.FormatInt(parsed.Repository.ID, 10),
			FullName:          parsed.Repository.FullName,
			DefaultBranch:     parsed.Repository.DefaultBranch,
			BaseSHA:           firstNonEmpty(parsed.PullRequest.Base.SHA, parsed.Before),
			HeadSHA:           firstNonEmpty(parsed.PullRequest.Head.SHA, parsed.After),
			PullRequestNumber: parsed.PullRequest.Number,
		}

		duplicate, err := store.RecordDeliveryAndEnqueue(r.Context(), evt)
		if err != nil {
			log.Printf("webhook persistence failed: %v", err)
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"code": "UPSTREAM_UNAVAILABLE", "message": "failed to persist webhook"})
			return
		}
		if duplicate {
			writeJSON(w, http.StatusOK, map[string]string{"status": "duplicate", "deliveryId": deliveryID})
			return
		}

		writeJSON(w, http.StatusAccepted, map[string]string{
			"status":     "accepted",
			"deliveryId": deliveryID,
			"eventType":  domainType,
		})
	}
}

func mapDomainEventType(eventName, action string) (string, bool) {
	switch eventName {
	case "push":
		return "RepositoryUpdated", true
	case "pull_request":
		switch action {
		case "opened", "reopened":
			return "PullRequestOpened", true
		case "synchronize":
			return "PullRequestUpdated", true
		}
	}
	return "", false
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		fmt.Printf("webhook json encode failed: %v\n", err)
	}
}
