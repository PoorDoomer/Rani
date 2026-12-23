// Package staffauth provides staff authentication primitives: Argon2id password
// hashing, RFC 6238 TOTP verification, and HMAC-signed session tokens.
package staffauth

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
	// Argon2id parameters used by HashPassword (OWASP-recommended baseline).
	argonTime    = 2
	argonMemory  = 64 * 1024 // KiB
	argonThreads = 2
	argonKeyLen  = 32
	argonSaltLen = 16

	// Limits applied when parsing a stored hash so a corrupted or hostile
	// encoded string cannot trigger unbounded work or allocation.
	maxArgonMemory  = 4 * 1024 * 1024 // KiB (4 GiB)
	maxArgonTime    = 100
	maxArgonThreads = 64
	maxArgonHashLen = 128
)

// ErrInvalidHash is returned when an encoded password hash is malformed.
var ErrInvalidHash = errors.New("staffauth: invalid password hash")

// HashPassword derives an Argon2id hash of password and returns a PHC-style
// encoded string:
//
//	$argon2id$v=19$m=65536,t=2,p=2$<b64salt>$<b64hash>
//
// Salt and hash use unpadded standard base64.
func HashPassword(password string) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("staffauth: generate salt: %w", err)
	}
	hash := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(hash),
	), nil
}

// VerifyPassword reports whether password matches encoded. It recomputes the
// Argon2id hash using the parameters stored in encoded and compares the results
// in constant time. Malformed encodings return false.
func VerifyPassword(password, encoded string) bool {
	params, ok := parsePasswordHash(encoded)
	if !ok {
		return false
	}
	got := argon2.IDKey([]byte(password), params.salt, params.time, params.memory, params.threads, uint32(len(params.hash)))
	return subtle.ConstantTimeCompare(got, params.hash) == 1
}

type argonParams struct {
	memory  uint32
	time    uint32
	threads uint8
	salt    []byte
	hash    []byte
}

func parsePasswordHash(encoded string) (argonParams, bool) {
	var p argonParams
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return p, false
	}

	verStr, ok := strings.CutPrefix(parts[2], "v=")
	if !ok {
		return p, false
	}
	ver, err := strconv.Atoi(verStr)
	if err != nil || ver != argon2.Version {
		return p, false
	}

	var m, t, th string
	for _, field := range strings.Split(parts[3], ",") {
		name, value, found := strings.Cut(field, "=")
		if !found {
			return p, false
		}
		switch name {
		case "m":
			if m != "" {
				return p, false
			}
			m = value
		case "t":
			if t != "" {
				return p, false
			}
			t = value
		case "p":
			if th != "" {
				return p, false
			}
			th = value
		default:
			return p, false
		}
	}
	if m == "" || t == "" || th == "" {
		return p, false
	}

	mem, err := strconv.ParseUint(m, 10, 32)
	if err != nil || mem == 0 || mem > maxArgonMemory {
		return p, false
	}
	timeCost, err := strconv.ParseUint(t, 10, 32)
	if err != nil || timeCost == 0 || timeCost > maxArgonTime {
		return p, false
	}
	threads, err := strconv.ParseUint(th, 10, 8)
	if err != nil || threads == 0 || threads > maxArgonThreads {
		return p, false
	}

	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) == 0 {
		return p, false
	}
	hash, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(hash) == 0 || len(hash) > maxArgonHashLen {
		return p, false
	}

	p.memory = uint32(mem)
	p.time = uint32(timeCost)
	p.threads = uint8(threads)
	p.salt = salt
	p.hash = hash
	return p, true
}
