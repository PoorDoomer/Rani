package staffauth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

var testSessionSecret = []byte("test-session-secret-32-bytes-long!!")

func TestSessionIssueVerify(t *testing.T) {
	sm := NewSessionManager(testSessionSecret, 2*time.Hour)
	now := time.Unix(1_700_000_000, 0)

	token, err := sm.Issue("alice", "admin", now)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		t.Fatalf("token has %d parts, want 2: %q", len(parts), token)
	}

	// The MAC segment must be HMAC-SHA256 over the encoded payload segment.
	wantMAC := hmac.New(sha256.New, testSessionSecret)
	wantMAC.Write([]byte(parts[0]))
	wantMACSeg := base64.RawURLEncoding.EncodeToString(wantMAC.Sum(nil))
	if parts[1] != wantMACSeg {
		t.Fatalf("signature segment = %q, want HMAC-SHA256 %q", parts[1], wantMACSeg)
	}

	sess, err := sm.Verify(token, now)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if sess.Username != "alice" || sess.Role != "admin" {
		t.Fatalf("session identity = (%q, %q), want (alice, admin)", sess.Username, sess.Role)
	}
	if want := now.Add(2 * time.Hour); !sess.Exp.Equal(want) {
		t.Fatalf("Exp = %v, want %v", sess.Exp, want)
	}
	if sess.Nonce == "" {
		t.Fatal("Nonce is empty")
	}

	// Verify well before expiry.
	if _, err := sm.Verify(token, now.Add(time.Hour)); err != nil {
		t.Fatalf("Verify before expiry: %v", err)
	}

	// JSON payload contains the session fields (lowercase JSON names for
	// Username, Role, Exp, and Nonce).
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		t.Fatalf("decode payload segment: %v", err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	for _, key := range []string{"username", "role", "exp", "nonce"} {
		if _, ok := fields[key]; !ok {
			t.Errorf("payload JSON missing field %q: %s", key, raw)
		}
	}

	// Each issued token gets a fresh nonce.
	second, err := sm.Issue("alice", "admin", now)
	if err != nil {
		t.Fatalf("Issue second: %v", err)
	}
	if second == token {
		t.Fatal("two tokens issued for the same user and time are identical")
	}
	sess2, err := sm.Verify(second, now)
	if err != nil {
		t.Fatalf("Verify second: %v", err)
	}
	if sess2.Nonce == sess.Nonce {
		t.Fatal("two tokens share the same nonce")
	}
}

func TestSessionExpiry(t *testing.T) {
	sm := NewSessionManager(testSessionSecret, time.Hour)
	now := time.Unix(1_700_000_000, 0)
	token, err := sm.Issue("bob", "mod", now)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}

	if _, err := sm.Verify(token, now.Add(time.Hour-time.Nanosecond)); err != nil {
		t.Fatalf("Verify 1ns before expiry: %v", err)
	}
	if _, err := sm.Verify(token, now.Add(time.Hour)); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("Verify at expiry error = %v, want ErrSessionExpired", err)
	}
	if _, err := sm.Verify(token, now.Add(2*time.Hour)); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("Verify after expiry error = %v, want ErrSessionExpired", err)
	}
}

func TestSessionTampering(t *testing.T) {
	sm := NewSessionManager(testSessionSecret, time.Hour)
	now := time.Unix(1_700_000_000, 0)
	token, err := sm.Issue("carol", "user", now)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	parts := strings.Split(token, ".")

	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		t.Fatalf("decode payload: %v", err)
	}

	// Forge a payload with the role escalated and expiry extended, keeping the
	// original MAC.
	var payload Session
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	payload.Role = "admin"
	payload.Exp = now.Add(100 * time.Hour)
	forgedRaw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal forged payload: %v", err)
	}
	forged := base64.RawURLEncoding.EncodeToString(forgedRaw) + "." + parts[1]
	if _, err := sm.Verify(forged, now); !errors.Is(err, ErrSessionInvalid) {
		t.Fatalf("Verify forged payload error = %v, want ErrSessionInvalid", err)
	}

	// Tamper with the signature.
	sig := []byte(parts[1])
	if sig[0] == 'A' {
		sig[0] = 'B'
	} else {
		sig[0] = 'A'
	}
	if _, err := sm.Verify(parts[0]+"."+string(sig), now); !errors.Is(err, ErrSessionInvalid) {
		t.Fatalf("Verify tampered signature error = %v, want ErrSessionInvalid", err)
	}

	// A token signed with a different secret must fail.
	other := NewSessionManager([]byte("a-completely-different-secret-value"), time.Hour)
	if _, err := other.Verify(token, now); !errors.Is(err, ErrSessionInvalid) {
		t.Fatalf("Verify with other secret error = %v, want ErrSessionInvalid", err)
	}
	if _, err := sm.Verify(token, now); err != nil {
		t.Fatalf("original token no longer verifies: %v", err)
	}

	malformed := []string{
		"",
		".",
		"abc",
		"a.b.c",
		".abc",
		"abc.",
		"!!!.abc",
		"abc.!!!",
		" " + token,
		token + "x",
	}
	for _, tok := range malformed {
		if _, err := sm.Verify(tok, now); !errors.Is(err, ErrSessionInvalid) {
			t.Errorf("Verify(%q) error = %v, want ErrSessionInvalid", tok, err)
		}
	}
}

func TestSessionManagerConstructionAndConfig(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)

	// NewSessionManager copies the secret; later mutation of the caller's slice
	// must not invalidate existing tokens.
	secret := []byte("mutable-secret-value-for-session-tests")
	sm := NewSessionManager(secret, time.Hour)
	token, err := sm.Issue("dave", "user", now)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	secret[0] ^= 0xff
	if _, err := sm.Verify(token, now); err != nil {
		t.Fatalf("Verify after caller mutated secret slice: %v", err)
	}

	// Empty secret / non-positive TTL / empty username are rejected.
	noSecret := NewSessionManager(nil, time.Hour)
	if _, err := noSecret.Issue("dave", "user", now); !errors.Is(err, ErrInvalidSecret) {
		t.Fatalf("Issue with empty secret error = %v, want ErrInvalidSecret", err)
	}
	if _, err := noSecret.Verify(token, now); !errors.Is(err, ErrInvalidSecret) {
		t.Fatalf("Verify with empty secret error = %v, want ErrInvalidSecret", err)
	}

	noTTL := NewSessionManager(testSessionSecret, 0)
	if _, err := noTTL.Issue("dave", "user", now); !errors.Is(err, ErrInvalidTTL) {
		t.Fatalf("Issue with zero TTL error = %v, want ErrInvalidTTL", err)
	}

	if _, err := sm.Issue("", "user", now); !errors.Is(err, ErrEmptyUsername) {
		t.Fatalf("Issue with empty username error = %v, want ErrEmptyUsername", err)
	}

	var nilMgr *SessionManager
	if _, err := nilMgr.Issue("dave", "user", now); !errors.Is(err, ErrInvalidSecret) {
		t.Fatalf("nil manager Issue error = %v, want ErrInvalidSecret", err)
	}

	// Zero times use the current clock.
	live, err := sm.Issue("erin", "user", time.Time{})
	if err != nil {
		t.Fatalf("Issue with zero now: %v", err)
	}
	sess, err := sm.Verify(live, time.Time{})
	if err != nil {
		t.Fatalf("Verify with zero now: %v", err)
	}
	if time.Until(sess.Exp) <= 0 || time.Until(sess.Exp) > time.Hour+time.Minute {
		t.Fatalf("live session expiry %v is not within the expected window", sess.Exp)
	}
}
