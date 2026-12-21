package config

import (
	"os"
	"strconv"
)

func Port() string {
	if value := os.Getenv("PORT"); value != "" {
		return value
	}
	return "8081"
}

func MaxViolations() int {
	n, err := strconv.Atoi(os.Getenv("MAX_VIOLATIONS"))
	if err != nil || n < 1 || n > 1000 {
		return 100
	}
	return n
}

func DatabaseURL() string { return os.Getenv("DATABASE_URL") }
