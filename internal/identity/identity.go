// Package identity implements anonymous posting identities: default
// "Charmol" names, classic and secure tripcodes, thread-scoped ephemeral
// poster IDs, and anonymous self-delete tokens.
package identity

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
	"unicode"
)

const (
	// DefaultAnonName is the fallback persona when no default is configured.
	DefaultAnonName = "Charmol"
	// MaxNameRunes caps the display name length.
	MaxNameRunes = 40
)

// TripcodeMode describes how a tripcode secret was supplied.
type TripcodeMode uint8

const (
	TripNone TripcodeMode = iota
	TripClassic
	TripSecure
)

// TripcodeInput is the parsed form of a raw name field.
//
//	"Alice"          -> {Name: "Alice", Mode: TripNone}
//	"Alice#secret"   -> {Name: "Alice", Secret: "secret", Mode: TripClassic}
//	"Alice##secret"  -> {Name: "Alice", Secret: "secret", Mode: TripSecure}
type TripcodeInput struct {
	Name   string
	Secret string
	Mode   TripcodeMode
}

// HasTripcode reports whether a non-empty secret was supplied.
func (t TripcodeInput) HasTripcode() bool {
	return t.Mode != TripNone && t.Secret != ""
}

// sanitizeName strips control characters, trims surrounding spaces and caps
// the result to MaxNameRunes runes.
func sanitizeName(raw string) string {
	var b strings.Builder
	count := 0
	for _, r := range raw {
		if unicode.IsControl(r) {
			continue
		}
		if count >= MaxNameRunes {
			break
		}
		b.WriteRune(r)
		count++
	}
	return strings.TrimSpace(b.String())
}

func anonOrCharmol(defaultAnon string) string {
	if n := sanitizeName(defaultAnon); n != "" {
		return n
	}
	return DefaultAnonName
}

// ParseTripcodeInput splits a raw name field into display name and tripcode
// secret/mode, applying sanitization and the default anonymous name.
func ParseTripcodeInput(raw, defaultAnon string) TripcodeInput {
	fallback := anonOrCharmol(defaultAnon)

	namePart := raw
	mode := TripNone
	secret := ""

	if idx := strings.IndexByte(raw, '#'); idx >= 0 {
		namePart = raw[:idx]
		rest := raw[idx+1:]
		if strings.HasPrefix(rest, "#") {
			mode = TripSecure
			secret = rest[1:]
		} else {
			mode = TripClassic
			secret = rest
		}
		// A tripcode secret is never part of the display name; strip control
		// characters and trim surrounding spaces.
		secret = strings.TrimSpace(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return -1
			}
			return r
		}, secret))
		if secret == "" {
			mode = TripNone
		}
	}

	name := sanitizeName(namePart)
	if name == "" {
		name = fallback
	}
	return TripcodeInput{Name: name, Secret: secret, Mode: mode}
}

// NormalizeName returns the display name and password part of a raw name
// field. The password keeps a leading "#" when a secure tripcode ("##") was
// supplied, so "secret" is classic and "#secret" is secure. It is empty when
// no tripcode was provided. Use ParseTripcodeInput when an explicit mode is
// preferred over the prefix convention.
func NormalizeName(raw, defaultAnon string) (name, password string) {
	in := ParseTripcodeInput(raw, defaultAnon)
	switch in.Mode {
	case TripClassic:
		return in.Name, in.Secret
	case TripSecure:
		return in.Name, "#" + in.Secret
	default:
		return in.Name, ""
	}
}

// Resolver computes tripcodes and poster IDs from configured server secrets.
type Resolver struct {
	SecureSecret []byte
	BoardSecret  []byte
	Epoch        int16
}

// ParseName parses a raw name field and derives the display name and tripcode.
// tripClassic is empty for non-classic inputs; tripSecureSecret is the raw
// secure secret (empty when none) so callers may decide whether to expose it.
func (r *Resolver) ParseName(raw, defaultAnon string) (displayName string, tripClassic string, tripSecureSecret string) {
	in := ParseTripcodeInput(raw, defaultAnon)
	switch in.Mode {
	case TripClassic:
		tripClassic = r.TripcodeClassic(in.Secret)
	case TripSecure:
		tripSecureSecret = in.Secret
		displayName = in.Name
		return displayName, "", tripSecureSecret
	}
	return in.Name, tripClassic, ""
}

// TripcodeClassic derives the deterministic public tripcode for a classic
// "Name#secret" input: "!" followed by base64url(no padding) of the first 9
// bytes of SHA-256(secret).
func (r *Resolver) TripcodeClassic(secret string) string {
	if secret == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(secret))
	return "!" + base64.RawURLEncoding.EncodeToString(sum[:9])
}

// TripcodeSecure derives the server-keyed secure tripcode for a "Name##secret"
// input: "!!" followed by base64url(no padding) of the first 10 bytes of
// HMAC-SHA256(SecureSecret, secret).
func (r *Resolver) TripcodeSecure(secret string) string {
	if secret == "" {
		return ""
	}
	mac := hmac.New(sha256.New, r.SecureSecret)
	mac.Write([]byte(secret))
	sum := mac.Sum(nil)
	return "!!" + base64.RawURLEncoding.EncodeToString(sum[:10])
}

// ThreadPosterID derives a thread-scoped poster ID using the resolver's
// BoardSecret.
func (r *Resolver) ThreadPosterID(threadID int64, ipToken []byte) string {
	return ThreadPosterID(r.BoardSecret, threadID, ipToken)
}

// Tripcode returns the tripcode tag for an explicit TripcodeInput, or "" when
// no secret was supplied.
func (r *Resolver) Tripcode(in TripcodeInput) string {
	switch in.Mode {
	case TripClassic:
		return r.TripcodeClassic(in.Secret)
	case TripSecure:
		return r.TripcodeSecure(in.Secret)
	default:
		return ""
	}
}

// ThreadPosterID returns an 8-character URL-safe, unpadded thread-scoped
// poster ID derived from the board secret, thread ID, and blinded IP token.
func ThreadPosterID(boardSecret []byte, threadID int64, ipToken []byte) string {
	mac := hmac.New(sha256.New, boardSecret)
	fmt.Fprintf(mac, "%d|", threadID)
	mac.Write([]byte(hex.EncodeToString(ipToken)))
	sum := mac.Sum(nil)
	return base64.RawURLEncoding.EncodeToString(sum[:6])
}

// NewDeleteToken generates a 256-bit anonymous self-deletion token.
func NewDeleteToken() string {
	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		panic("identity: crypto/rand failed: " + err.Error())
	}
	return base64.RawURLEncoding.EncodeToString(buf[:])
}

// HashDeleteToken returns the SHA-256 digest of a delete token for storage.
func HashDeleteToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	out := make([]byte, len(sum))
	copy(out, sum[:])
	return out
}

// VerifyDeleteToken checks a presented token against its stored hash in
// constant time.
func VerifyDeleteToken(token string, hash []byte) bool {
	if token == "" || len(hash) != sha256.Size {
		return false
	}
	got := HashDeleteToken(token)
	return subtle.ConstantTimeCompare(got, hash) == 1
}
