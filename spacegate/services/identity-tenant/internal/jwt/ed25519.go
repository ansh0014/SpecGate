package jwt

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	commonv1 "github.com/specgate/specgate/shared/go/gen/common/v1"
)

const (
	jwtAlgEdDSA = "EdDSA"
	jwtType     = "JWT"
	keyIDLength = 16
)

type header struct {
	Alg string `json:"alg"`
	Typ string `json:"typ"`
	Kid string `json:"kid"`
}

type claims struct {
	Subject  string   `json:"sub"`
	TenantID string   `json:"tid"`
	OrgID    string   `json:"oid"`
	Scopes   []string `json:"scp"`
	IssuedAt int64    `json:"iat"`
	Expires  int64    `json:"exp"`
}

type jwk struct {
	Kty string `json:"kty"`
	Crv string `json:"crv"`
	Alg string `json:"alg"`
	Use string `json:"use"`
	Kid string `json:"kid"`
	X   string `json:"x"`
}

type jwks struct {
	Keys []jwk `json:"keys"`
}

// Signer issues and verifies Ed25519 (EdDSA) JWT access tokens and serves JWKS.
type Signer struct {
	privateKey ed25519.PrivateKey
	publicKey  ed25519.PublicKey
	keyID      string
}

// NewSigner loads a 32-byte hex seed when provided, or generates an ephemeral Ed25519 keypair.
func NewSigner(seedHex string) (*Signer, error) {
	var priv ed25519.PrivateKey
	if strings.TrimSpace(seedHex) != "" {
		seed, err := hex.DecodeString(strings.TrimSpace(seedHex))
		if err != nil || len(seed) != ed25519.SeedSize {
			return nil, fmt.Errorf("IDENTITY_SIGNING_KEY_HEX must be %d hex chars (32 bytes)", ed25519.SeedSize*2)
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
	return &Signer{
		privateKey: priv,
		publicKey:  pub,
		keyID:      hex.EncodeToString(sum[:])[:keyIDLength],
	}, nil
}

func (s *Signer) Issue(tenant *commonv1.TenantContext, ttl time.Duration) (string, time.Time, error) {
	if tenant == nil || tenant.GetTenantId() == "" {
		return "", time.Time{}, errors.New("tenant context is required")
	}

	now := time.Now().UTC()
	expiresAt := now.Add(ttl)

	hdrBytes, err := json.Marshal(header{Alg: jwtAlgEdDSA, Typ: jwtType, Kid: s.keyID})
	if err != nil {
		return "", time.Time{}, err
	}
	payloadBytes, err := json.Marshal(claims{
		Subject:  tenant.GetActor(),
		TenantID: tenant.GetTenantId(),
		OrgID:    tenant.GetOrgId(),
		Scopes:   tenant.GetScopes(),
		IssuedAt: now.Unix(),
		Expires:  expiresAt.Unix(),
	})
	if err != nil {
		return "", time.Time{}, err
	}

	signingInput := base64.RawURLEncoding.EncodeToString(hdrBytes) + "." + base64.RawURLEncoding.EncodeToString(payloadBytes)
	sig := ed25519.Sign(s.privateKey, []byte(signingInput))
	token := signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)
	return token, expiresAt, nil
}

// VerifyWithPublicKey validates an EdDSA JWT against an Ed25519 public key and expiration time.
func VerifyWithPublicKey(token string, pub ed25519.PublicKey, now time.Time) (*commonv1.TenantContext, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, errors.New("invalid jwt format")
	}

	hdrBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, errors.New("invalid jwt header encoding")
	}
	var hdr header
	if err := json.Unmarshal(hdrBytes, &hdr); err != nil || hdr.Alg != jwtAlgEdDSA {
		return nil, errors.New("unsupported jwt algorithm")
	}

	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, errors.New("invalid jwt signature encoding")
	}
	signingInput := parts[0] + "." + parts[1]
	if !ed25519.Verify(pub, []byte(signingInput), sigBytes) {
		return nil, errors.New("invalid jwt signature")
	}

	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, errors.New("invalid jwt payload encoding")
	}
	var c claims
	if err := json.Unmarshal(payloadBytes, &c); err != nil {
		return nil, errors.New("invalid jwt claims")
	}
	if c.TenantID == "" || now.UTC().Unix() >= c.Expires {
		return nil, errors.New("jwt expired or missing tenant")
	}

	return &commonv1.TenantContext{
		TenantId: c.TenantID,
		OrgId:    c.OrgID,
		Actor:    c.Subject,
		Scopes:   c.Scopes,
	}, nil
}

func (s *Signer) Verify(token string) (*commonv1.TenantContext, error) {
	return VerifyWithPublicKey(token, s.publicKey, time.Now().UTC())
}

func (s *Signer) JWKSJSON() ([]byte, error) {
	return json.Marshal(jwks{
		Keys: []jwk{
			{
				Kty: "OKP",
				Crv: "Ed25519",
				Alg: jwtAlgEdDSA,
				Use: "sig",
				Kid: s.keyID,
				X:   base64.RawURLEncoding.EncodeToString(s.publicKey),
			},
		},
	})
}

// ParseEd25519JWKS extracts kid -> Ed25519 public key map from a JWKS JSON payload.
func ParseEd25519JWKS(raw []byte) (map[string]ed25519.PublicKey, error) {
	var set jwks
	if err := json.Unmarshal(raw, &set); err != nil {
		return nil, err
	}
	keys := make(map[string]ed25519.PublicKey, len(set.Keys))
	for _, k := range set.Keys {
		if k.Kty != "OKP" || k.Crv != "Ed25519" || k.X == "" {
			continue
		}
		pubBytes, err := base64.RawURLEncoding.DecodeString(k.X)
		if err != nil || len(pubBytes) != ed25519.PublicKeySize {
			continue
		}
		keys[k.Kid] = ed25519.PublicKey(pubBytes)
	}
	if len(keys) == 0 {
		return nil, errors.New("jwks contains no valid Ed25519 keys")
	}
	return keys, nil
}
