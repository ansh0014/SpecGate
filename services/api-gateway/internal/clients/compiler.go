package clients

import (
	"io"
	"net/http"
	"strings"
	"time"
)

var HTTP = &http.Client{Timeout: 5 * time.Second}

func Forward(w http.ResponseWriter, r *http.Request, base, path string) {
	request, err := http.NewRequestWithContext(r.Context(), r.Method, strings.TrimRight(base, "/")+path, r.Body)
	if err != nil {
		http.Error(w, "upstream request failed", http.StatusBadGateway)
		return
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := HTTP.Do(request)
	if err != nil {
		http.Error(w, "upstream unavailable", http.StatusBadGateway)
		return
	}
	defer response.Body.Close()
	w.Header().Set("Content-Type", response.Header.Get("Content-Type"))
	w.WriteHeader(response.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(response.Body, 5<<20))
}
