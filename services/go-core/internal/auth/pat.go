package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
)

// PATPrefix is the mandatory prefix for RecallVault personal access tokens.
const PATPrefix = "rv_pat_"

// GeneratedPAT holds a newly minted token (plaintext returned once) and its DB hash.
type GeneratedPAT struct {
	Plaintext string
	Prefix    string
	HashHex   string
}

// GeneratePAT mints a high-entropy rv_pat_ personal access token and computes its SHA-256 hash.
func GeneratePAT() (GeneratedPAT, error) {
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return GeneratedPAT{}, fmt.Errorf("generate PAT randomness: %w", err)
	}
	body := base64.RawURLEncoding.EncodeToString(raw)
	plaintext := PATPrefix + body
	prefix := plaintext
	if len(prefix) > 12 {
		prefix = prefix[:12]
	}
	return GeneratedPAT{
		Plaintext: plaintext,
		Prefix:    prefix,
		HashHex:   HashPAT(plaintext),
	}, nil
}

// HashPAT computes the lowercase hex SHA-256 digest stored in api_tokens.token_hash.
func HashPAT(plaintext string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(plaintext)))
	return hex.EncodeToString(sum[:])
}

// HasScope checks whether a PAT's scope list authorizes the required scope.
func HasScope(scopes []string, required string) bool {
	for _, s := range scopes {
		if s == required {
			return true
		}
	}
	return false
}
