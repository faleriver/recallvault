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

const (
	// DefaultTicketTTL is the maximum 30-second validity window for direct upload/SSE short tickets.
	DefaultTicketTTL = 30 * time.Second
	// BlobReadTicketTTL is the 15-minute validity window scoped strictly to read-only blob/thumbnail URLs
	// so masonry scrolling never hits 401 broken images after 30 seconds.
	BlobReadTicketTTL = 15 * time.Minute
	// ScopeBlobRead authorizes read-only GET /direct/v1/blobs/* requests only.
	ScopeBlobRead = "blob:read"
)

// TicketClaims represents the signed payload of an HMAC short ticket.
type TicketClaims struct {
	UserID string `json:"uid"`
	Scope  string `json:"scope"` // "upload" | "sse" | "blob:read" | "all"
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

// Mint signs a short ticket valid for at most 30s (upload/sse/all) or 15m (blob:read only).
func (s *TicketSigner) Mint(userID, scope string, ttl time.Duration) (string, time.Time, error) {
	if userID == "" {
		return "", time.Time{}, errors.New("ticket userID cannot be empty")
	}
	if scope == "" {
		scope = "all"
	}
	maxTTL := DefaultTicketTTL
	if scope == ScopeBlobRead {
		maxTTL = BlobReadTicketTTL
	}
	if ttl <= 0 || ttl > maxTTL {
		ttl = maxTTL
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
