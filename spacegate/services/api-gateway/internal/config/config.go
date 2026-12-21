package config

import (
	"errors"
	"os"
	"strings"
)

type Config struct {
	Port        string
	HMACSecret  string
	VerifierURL string
	CompilerURL string
}

func readEnvOrSecret(envKey, secretPath string) string {
	if value := strings.TrimSpace(os.Getenv(envKey)); value != "" {
		return value
	}
	if data, err := os.ReadFile(secretPath); err == nil {
		return strings.TrimSpace(string(data))
	}
	return ""
}

func Load() (Config, error) {
	secret := readEnvOrSecret("SPECGATE_HMAC_SECRET", "/run/secrets/specgate_hmac_secret")
	if secret == "" {
		return Config{}, errors.New("SPECGATE_HMAC_SECRET is required")
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	verifier := os.Getenv("VERIFIER_URL")
	if verifier == "" {
		verifier = "http://localhost:8081"
	}
	compiler := os.Getenv("COMPILER_URL")
	if compiler == "" {
		compiler = "http://localhost:8082"
	}
	return Config{Port: port, HMACSecret: secret, VerifierURL: verifier, CompilerURL: compiler}, nil
}
