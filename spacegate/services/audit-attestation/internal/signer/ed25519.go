package signer

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const keyIDLength = 16

// Statement is the canonical payload cryptographically bound to a verification verdict.
type Statement struct {
	TenantID       string `json:"tenantId"`
	RepositoryID   string `json:"repositoryId"`
	BaseSHA        string `json:"baseSha"`
	HeadSHA        string `json:"headSha"`
	PolicyTreeHash string `json:"policyTreeHash"`
	ContractHash   string `json:"contractHash"`
	DiffHash       string `json:"diffHash"`
	Verdict        string `json:"verdict"`
	EvidenceHash   string `json:"evidenceHash"`
	IssuedAt       string `json:"issuedAt"`
}

// Ed25519Signer signs and verifies canonical attestation statements.
type Ed25519Signer struct {
	privateKey ed25519.PrivateKey
	publicKey  ed25519.PublicKey
	keyID      string
}

func NewEd25519Signer(seedHex string) (*Ed25519Signer, error) {
	var priv ed25519.PrivateKey
	if strings.TrimSpace(seedHex) != "" {
		seed, err := hex.DecodeString(strings.TrimSpace(seedHex))
		if err != nil || len(seed) != ed25519.SeedSize {
			return nil, fmt.Errorf("ATTESTATION_SIGNING_KEY_HEX must be %d hex chars (32 bytes)", ed25519.SeedSize*2)
		}
		priv = ed25519.NewKeyFromSeed(seed)
	} else {
		_, generatedPriv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, err
		}
		priv = generatedPriv
	}

	pub := priv.Public().(ed25519.PublicKey)
	sum := sha256.Sum256(pub)
	return &Ed25519Signer{
		privateKey: priv,
		publicKey:  pub,
		keyID:      hex.EncodeToString(sum[:])[:keyIDLength],
	}, nil
}

func (s *Ed25519Signer) KeyID() string {
	return s.keyID
}

func (s *Ed25519Signer) Sign(stmt Statement) (statementJSON []byte, signatureB64 string, err error) {
	if stmt.IssuedAt == "" {
		stmt.IssuedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	statementJSON, err = json.Marshal(stmt)
	if err != nil {
		return nil, "", err
	}
	sig := ed25519.Sign(s.privateKey, statementJSON)
	return statementJSON, base64.StdEncoding.EncodeToString(sig), nil
}

func (s *Ed25519Signer) Verify(statementJSON []byte, signatureB64 string) bool {
	sig, err := base64.StdEncoding.DecodeString(signatureB64)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return false
	}
	return ed25519.Verify(s.publicKey, statementJSON, sig)
}
