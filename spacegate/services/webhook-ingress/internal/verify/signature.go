package verify

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

const sigPrefix = "sha256="

// GitHubSignature256 validates GitHub's X-Hub-Signature-256 header in constant time.
func GitHubSignature256(secret string, payload []byte, signatureHeader string) bool {
	if secret == "" || !strings.HasPrefix(signatureHeader, sigPrefix) {
		return false
	}
	providedHex := strings.TrimPrefix(signatureHeader, sigPrefix)
	providedMAC, err := hex.DecodeString(providedHex)
	if err != nil {
		return false
	}

	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(payload)
	expectedMAC := mac.Sum(nil)
	return hmac.Equal(providedMAC, expectedMAC)
}
