package auth

import (
	"strings"
	"testing"
	"time"
)

func TestPasswordArgon2id(t *testing.T) {
	t.Parallel()

	if _, err := HashPassword("short"); err == nil {
		t.Fatal("expected error for short password")
	}

	hash, err := HashPassword("correct-horse-battery-staple")
	if err != nil {
		t.Fatalf("HashPassword error: %v", err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=19$") {
		t.Fatalf("unexpected PHC prefix: %s", hash)
	}

	ok, err := VerifyPassword("correct-horse-battery-staple", hash)
	if err != nil || !ok {
		t.Fatalf("VerifyPassword valid failed: ok=%v err=%v", ok, err)
	}

	ok, err = VerifyPassword("wrong-password", hash)
	if err != nil || ok {
		t.Fatalf("VerifyPassword wrong password should be false: ok=%v err=%v", ok, err)
	}
}

func TestPATGeneration(t *testing.T) {
	t.Parallel()

	gen, err := GeneratePAT()
	if err != nil {
		t.Fatalf("GeneratePAT error: %v", err)
	}
	if !strings.HasPrefix(gen.Plaintext, PATPrefix) {
		t.Fatalf("expected prefix %s, got %s", PATPrefix, gen.Plaintext)
	}
	if len(gen.HashHex) != 64 {
		t.Fatalf("expected 64-char SHA-256 hex, got %d", len(gen.HashHex))
	}
	if HashPAT(gen.Plaintext) != gen.HashHex {
		t.Fatal("HashPAT mismatch")
	}
	if !HasScope([]string{"read", "ingest:write"}, "ingest:write") {
		t.Fatal("expected HasScope true")
	}
	if HasScope([]string{"read"}, "ingest:write") {
		t.Fatal("expected HasScope false")
	}
}

func TestTicketSignerLifecycle(t *testing.T) {
	t.Parallel()

	now := time.Unix(1700000000, 0).UTC()
	signer := NewTicketSigner("test-hmac-secret-32-bytes-minimum")
	signer.nowFn = func() time.Time { return now }

	tok, exp, err := signer.Mint("user-123", "upload", 30*time.Second)
	if err != nil {
		t.Fatalf("Mint error: %v", err)
	}
	if exp.Sub(now) != 30*time.Second {
		t.Fatalf("expected 30s TTL, got %v", exp.Sub(now))
	}

	claims, err := signer.Verify(tok, "upload")
	if err != nil || claims.UserID != "user-123" {
		t.Fatalf("Verify valid ticket failed: claims=%+v err=%v", claims, err)
	}

	// Wrong scope rejected
	if _, err := signer.Verify(tok, "sse"); err == nil {
		t.Fatal("expected scope mismatch error")
	}

	// Tampered signature rejected
	if _, err := signer.Verify(tok+"x", "upload"); err == nil {
		t.Fatal("expected tampered signature rejection")
	}

	// Expired ticket rejected
	signer.nowFn = func() time.Time { return now.Add(31 * time.Second) }
	if _, err := signer.Verify(tok, "upload"); err == nil {
		t.Fatal("expected expired ticket rejection")
	}

	// blob:read ticket supports 15-minute TTL but MUST NOT authorize upload or sse
	signer.nowFn = func() time.Time { return now }
	blobTok, blobExp, err := signer.Mint("user-123", ScopeBlobRead, BlobReadTicketTTL)
	if err != nil {
		t.Fatalf("Mint blob:read error: %v", err)
	}
	if blobExp.Sub(now) != BlobReadTicketTTL {
		t.Fatalf("expected 15m TTL for blob:read, got %v", blobExp.Sub(now))
	}
	if _, err := signer.Verify(blobTok, "upload"); err == nil {
		t.Fatal("blob:read ticket must not authorize upload scope")
	}
	signer.nowFn = func() time.Time { return now.Add(14 * time.Minute) }
	if _, err := signer.Verify(blobTok, ScopeBlobRead); err != nil {
		t.Fatalf("blob:read ticket should still be valid at 14m: %v", err)
	}

	if !VerifyInternalSecret("sec-123", "sec-123") || VerifyInternalSecret("sec-123", "sec-456") {
		t.Fatal("VerifyInternalSecret mismatch")
	}
}
