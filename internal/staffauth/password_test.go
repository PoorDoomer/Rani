package staffauth

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestHashPasswordFormatAndVerify(t *testing.T) {
	const password = "correct horse battery staple"
	encoded, err := HashPassword(password)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}

	const wantPrefix = "$argon2id$v=19$m=65536,t=2,p=2$"
	if !strings.HasPrefix(encoded, wantPrefix) {
		t.Fatalf("encoded = %q, want prefix %q", encoded, wantPrefix)
	}
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 {
		t.Fatalf("encoded has %d parts, want 6: %q", len(parts), encoded)
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		t.Fatalf("decode salt: %v", err)
	}
	if len(salt) != 16 {
		t.Fatalf("salt length = %d, want 16", len(salt))
	}
	hash, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		t.Fatalf("decode hash: %v", err)
	}
	if len(hash) != 32 {
		t.Fatalf("hash length = %d, want 32", len(hash))
	}

	if !VerifyPassword(password, encoded) {
		t.Fatal("VerifyPassword rejected the correct password")
	}
	if VerifyPassword("wrong password", encoded) {
		t.Fatal("VerifyPassword accepted a wrong password")
	}
	if VerifyPassword(password+" ", encoded) {
		t.Fatal("VerifyPassword accepted a password with trailing space")
	}
	if VerifyPassword("", encoded) {
		t.Fatal("VerifyPassword accepted an empty password")
	}
}

func TestHashPasswordSaltedAndEmpty(t *testing.T) {
	a, err := HashPassword("same-password")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	b, err := HashPassword("same-password")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if a == b {
		t.Fatal("two hashes of the same password are identical; salt is not random")
	}
	if !VerifyPassword("same-password", a) || !VerifyPassword("same-password", b) {
		t.Fatal("VerifyPassword failed on salted hashes")
	}

	empty, err := HashPassword("")
	if err != nil {
		t.Fatalf("HashPassword(empty): %v", err)
	}
	if !VerifyPassword("", empty) {
		t.Fatal("VerifyPassword rejected the empty password it hashed")
	}
	if VerifyPassword("x", empty) {
		t.Fatal("VerifyPassword accepted a non-empty password for an empty hash")
	}
}

func TestVerifyPasswordTamperedAndMalformed(t *testing.T) {
	encoded, err := HashPassword("secret")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}

	// Flip a base64 character inside the digest (well away from the unused
	// trailing bits) so the encoding stays valid but the hash bytes change.
	pos := len(encoded) - 4
	flipped := encoded[:pos] + string(flipB64Char(encoded[pos])) + encoded[pos+1:]
	if VerifyPassword("secret", flipped) {
		t.Fatal("VerifyPassword accepted a hash with a corrupted digest")
	}

	malformed := []string{
		"",
		"plaintext",
		"$argon2id$v=19$m=65536,t=2,p=2$onlyfive",
		"$argon2id$v=19$m=65536,t=2,p=2$c2FsdHNhbHRzYWx0c2FsdA$" + "!!!!",
		"$argon2i$v=19$m=65536,t=2,p=2$c2FsdHNhbHRzYWx0c2FsdA$aGFzaA",
		"$argon2id$v=18$m=65536,t=2,p=2$c2FsdHNhbHRzYWx0c2FsdA$aGFzaA",
		"$argon2id$v=19$m=65536,t=2$c2FsdHNhbHRzYWx0c2FsdA$aGFzaA",
		"$argon2id$v=19$m=0,t=2,p=2$c2FsdHNhbHRzYWx0c2FsdA$aGFzaA",
		"$argon2id$v=19$m=65536,t=0,p=2$c2FsdHNhbHRzYWx0c2FsdA$aGFzaA",
		"$argon2id$v=19$m=65536,t=2,p=0$c2FsdHNhbHRzYWx0c2FsdA$aGFzaA",
		"$argon2id$v=19$m=99999999,t=2,p=2$c2FsdHNhbHRzYWx0c2FsdA$aGFzaA",
		"$argon2id$v=19$m=65536,t=2,p=2$c2FsdHNhbHRzYWx0c2FsdA$aGFzaA$extra",
		"$argon2id$v=19$m=65536,t=2,x=2$c2FsdHNhbHRzYWx0c2FsdA$aGFzaA",
		"$argon2id$v=19$m=abc,t=2,p=2$c2FsdHNhbHRzYWx0c2FsdA$aGFzaA",
		"$argon2id$v=19$m=65536,t=2,p=256$c2FsdHNhbHRzYWx0c2FsdA$aGFzaA",
	}
	for _, enc := range malformed {
		if VerifyPassword("secret", enc) {
			t.Errorf("VerifyPassword accepted malformed hash %q", enc)
		}
	}
}

func flipB64Char(c byte) byte {
	switch c {
	case 'A':
		return 'B'
	case 'B':
		return 'C'
	default:
		return 'A'
	}
}
