// Package auth implements Argon2id passwords, revocable rv_pat_ PATs, and 30s HMAC short tickets.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	argonMemoryKB   uint32 = 64 * 1024 // 64 MiB
	argonIterations uint32 = 3
	argonThreads    uint8  = 2
	argonKeyLen     uint32 = 32
	argonSaltLen           = 16
)

// HashPassword hashes a plaintext password into a standard Argon2id PHC string.
func HashPassword(password string) (string, error) {
	if len(password) < 8 {
		return "", errors.New("password must be at least 8 characters")
	}
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate argon2 salt: %w", err)
	}
	hash := argon2.IDKey([]byte(password), salt, argonIterations, argonMemoryKB, argonThreads, argonKeyLen)
	b64Salt := base64.RawStdEncoding.EncodeToString(salt)
	b64Hash := base64.RawStdEncoding.EncodeToString(hash)
	return fmt.Sprintf(
		"$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemoryKB, argonIterations, argonThreads, b64Salt, b64Hash,
	), nil
}

// VerifyPassword verifies a plaintext password against a stored Argon2id PHC string in constant time.
func VerifyPassword(password, encodedHash string) (bool, error) {
	parts := strings.Split(encodedHash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errors.New("invalid argon2id hash format")
	}
	var mem uint32
	var iters uint32
	var threads uint8
	for _, kv := range strings.Split(parts[3], ",") {
		pair := strings.SplitN(kv, "=", 2)
		if len(pair) != 2 {
			return false, errors.New("invalid argon2id parameters")
		}
		val, err := strconv.ParseUint(pair[1], 10, 32)
		if err != nil {
			return false, fmt.Errorf("parse argon2id param %s: %w", pair[0], err)
		}
		switch pair[0] {
		case "m":
			mem = uint32(val)
		case "t":
			iters = uint32(val)
		case "p":
			threads = uint8(val)
		}
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, fmt.Errorf("decode argon2 salt: %w", err)
	}
	expectedHash, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false, fmt.Errorf("decode argon2 hash: %w", err)
	}
	if len(expectedHash) == 0 {
		return false, errors.New("empty argon2 hash")
	}
	derived := argon2.IDKey([]byte(password), salt, iters, mem, threads, uint32(len(expectedHash)))
	return subtle.ConstantTimeCompare(derived, expectedHash) == 1, nil
}
