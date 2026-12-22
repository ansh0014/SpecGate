package clients

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/specgate/specgate/shared/go/types"
)

const (
	upstreamTimeout      = 15 * time.Second
	maxUpstreamBodyBytes = 5 << 20
)

var HTTP = &http.Client{Timeout: upstreamTimeout}

func Forward(w http.ResponseWriter, r *http.Request, baseURL, targetPath string) {
	fullURL := strings.TrimRight(baseURL, "/") + targetPath
	if r.URL.RawQuery != "" {
		fullURL += "?" + r.URL.RawQuery
	}

	upstreamReq, err := http.NewRequestWithContext(r.Context(), r.Method, fullURL, r.Body)
	if err != nil {
		writeUpstreamError(w, http.StatusBadGateway, "UPSTREAM_UNAVAILABLE", "failed to construct upstream request")
		return
	}

	upstreamReq.Header.Set("Content-Type", "application/json")
	if tenantID := r.Header.Get("X-Tenant-Id"); tenantID != "" {
		upstreamReq.Header.Set("X-Tenant-Id", tenantID)
	}
	if traceParent := r.Header.Get("traceparent"); traceParent != "" {
		upstreamReq.Header.Set("traceparent", traceParent)
	}

	upstreamResp, err := HTTP.Do(upstreamReq)
	if err != nil {
		writeUpstreamError(w, http.StatusBadGateway, "UPSTREAM_UNAVAILABLE", "upstream service unavailable")
		return
	}
	defer upstreamResp.Body.Close()

	if contentType := upstreamResp.Header.Get("Content-Type"); contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	w.WriteHeader(upstreamResp.StatusCode)
	if _, err := io.Copy(w, io.LimitReader(upstreamResp.Body, maxUpstreamBodyBytes)); err != nil {
		log.Printf("upstream response copy failed: %v", err)
	}
}

func writeUpstreamError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(types.APIError{Code: code, Message: message, Status: status}); err != nil {
		log.Printf("gateway error write failed: %v", err)
	}
}
