package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/specgate/specgate/services/verifier/internal/services"
	"github.com/specgate/specgate/services/verifier/internal/types"
)

// The CLI accepts a VerifyRequest JSON document on stdin and emits a scorecard.
func main() {
	var request types.VerifyRequest
	if err := json.NewDecoder(os.Stdin).Decode(&request); err != nil {
		fail(err)
	}
	card, err := services.Verify(request)
	if err != nil {
		fail(err)
	}
	if err := json.NewEncoder(os.Stdout).Encode(card); err != nil {
		fail(err)
	}
	if card.Verdict == "FAIL" {
		os.Exit(1)
	}
}

func fail(err error) {
	_, _ = fmt.Fprintln(os.Stderr, err)
	os.Exit(2)
}
