package config

import (
	"bufio"
	"errors"
	"os"
	"strconv"
	"strings"
)

const (
	defaultPGMaxConns = 10
	defaultPGMinConns = 2
)

type DatabaseConfig struct {
	URL      string
	MaxConns int
	MinConns int
}

// LoadDotEnv loads KEY=VALUE pairs from a .env file without overriding existing env vars.
func LoadDotEnv(path string) error {
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, rawValue, hasEquals := strings.Cut(line, "=")
		if !hasEquals {
			continue
		}
		key = strings.TrimSpace(key)
		value := strings.Trim(strings.TrimSpace(rawValue), `"'`)
		if key != "" && os.Getenv(key) == "" {
			if err := os.Setenv(key, value); err != nil {
				return err
			}
		}
	}
	return scanner.Err()
}

// LoadDatabaseConfig reads DATABASE_URL and pool limits from the environment.
func LoadDatabaseConfig() (DatabaseConfig, error) {
	databaseURL := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if databaseURL == "" {
		return DatabaseConfig{}, errors.New("DATABASE_URL is required")
	}

	maxConns := parseIntEnv("PG_MAX_CONNS", defaultPGMaxConns)
	minConns := parseIntEnv("PG_MIN_CONNS", defaultPGMinConns)
	if maxConns < 1 || minConns < 0 || minConns > maxConns {
		return DatabaseConfig{}, errors.New("invalid PG_MIN_CONNS / PG_MAX_CONNS")
	}

	return DatabaseConfig{
		URL:      databaseURL,
		MaxConns: maxConns,
		MinConns: minConns,
	}, nil
}

func parseIntEnv(key string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return parsed
}
