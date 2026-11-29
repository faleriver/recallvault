package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// DefaultTicketTTL is the maximum 30-second validity window for direct upload/SSE short tickets.
const DefaultTicketTTL = 30 * time.Second

// TicketClaims represents the signed payload of a 30-second HMAC short ticket.
type TicketClaims struct {
	UserID string `json:"uid"`
	Scope  string `json:"scope"` // "upload" | "sse" | "all"
	Exp    int64  `json:"exp"`
}

// TicketSigner mints and verifies short-lived HMAC-SHA256 tickets.
type TicketSigner struct {
	secret []byte
	nowFn  func() time.Time
}

// NewTicketSigner creates a TicketSigner bound to the shared HMAC secret.
func NewTicketSigner(secret string) *TicketSigner {
	return &TicketSigner{
		secret: []byte(secret),
		nowFn:  time.Now,
	}
}

// Mint signs a short ticket valid for at most 30 seconds.
func (s *TicketSigner) Mint(userID, scope string, ttl time.Duration) (string, time.Time, error) {
	if userID == "" {
		return "", time.Time{}, errors.New("ticket userID cannot be empty")
	}
	if ttl <= 0 || ttl > DefaultTicketTTL {
		ttl = DefaultTicketTTL
	}
	if scope == "" {
		scope = "all"
	}
	exp := s.nowFn().UTC().Add(ttl)
	claims := TicketClaims{
		UserID: userID,
		Scope:  scope,
		Exp:    exp.Unix(),
	}
	payloadBytes, err := json.Marshal(claims)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("marshal ticket claims: %w", err)
	}
	payloadEnc := base64.RawURLEncoding.EncodeToString(payloadBytes)
	sig := s.sign(payloadEnc)
	return payloadEnc + "." + sig, exp, nil
}

// Verify validates the HMAC signature and expiration timestamp in constant time.
func (s *TicketSigner) Verify(token, requiredScope string) (TicketClaims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return TicketClaims{}, errors.New("malformed ticket")
	}
	expectedSig := s.sign(parts[0])
	if subtle.ConstantTimeCompare([]byte(parts[1]), []byte(expectedSig)) != 1 {
		return TicketClaims{}, errors.New("invalid ticket signature")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return TicketClaims{}, fmt.Errorf("decode ticket payload: %w", err)
	}
	var claims TicketClaims
	if err := json.Unmarshal(raw, &claims); err != nil {
		return TicketClaims{}, fmt.Errorf("unmarshal ticket claims: %w", err)
	}
	if claims.UserID == "" || s.nowFn().UTC().Unix() > claims.Exp {
		return TicketClaims{}, errors.New("ticket expired")
	}
	if requiredScope != "" && claims.Scope != "all" && claims.Scope != requiredScope {
		return TicketClaims{}, fmt.Errorf("ticket scope %q does not allow %q", claims.Scope, requiredScope)
	}
	return claims, nil
}

func (s *TicketSigner) sign(payloadEnc string) string {
	mac := hmac.New(sha256.New, s.secret)
	_, _ = mac.Write([]byte(payloadEnc))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// VerifyInternalSecret performs a constant-time comparison against the shared internal BFF secret.
func VerifyInternalSecret(provided, expected string) bool {
	if provided == "" || expected == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) == 1
}
