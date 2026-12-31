package config

import (
	"errors"
	"os"
	"strings"
)

type Config struct {
	Port             string
	HMACSecret       string
	VerifierURL      string
	CompilerURL      string
	VerifierGRPCAddr string
	IdentityGRPCAddr string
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
	identityGRPC := strings.TrimSpace(os.Getenv("IDENTITY_GRPC_ADDR"))
	if secret == "" && identityGRPC == "" {
		return Config{}, errors.New("either IDENTITY_GRPC_ADDR or SPECGATE_HMAC_SECRET is required")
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
	verifierGRPC := strings.TrimSpace(os.Getenv("VERIFIER_GRPC_ADDR"))

	return Config{
		Port:             port,
		HMACSecret:       secret,
		VerifierURL:      verifier,
		CompilerURL:      compiler,
		VerifierGRPCAddr: verifierGRPC,
		IdentityGRPCAddr: identityGRPC,
	}, nil
}
