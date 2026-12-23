package pass

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

var testSvc *Service

func TestMain(m *testing.M) {
	svc, err := New(time.Hour)
	if err != nil {
		panic("failed to create test pass service: " + err.Error())
	}
	testSvc = svc
	os.Exit(m.Run())
}

// issueOne runs the full client/server token flow for message.
func issueOne(t *testing.T, svc *Service, message []byte) (sig []byte) {
	t.Helper()
	blinded, state, err := PrepareToken(svc.PublicKey(), message)
	if err != nil {
		t.Fatalf("PrepareToken: %v", err)
	}
	if len(blinded) != 256 {
		t.Fatalf("blinded message length = %d, want 256", len(blinded))
	}
	blindSig, err := svc.Issue(svc.PublicKey(), blinded)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	sig, err = FinalizeToken(state, blindSig)
	if err != nil {
		t.Fatalf("FinalizeToken: %v", err)
	}
	if len(sig) != 256 {
		t.Fatalf("signature length = %d, want 256", len(sig))
	}
	return sig
}

func TestIssueVerifyRedeem(t *testing.T) {
	msg := []byte("rani-pass-v1|test-message-redeem")
	sig := issueOne(t, testSvc, msg)

	pub := testSvc.PublicKey()
	if err := testSvc.Verify(pub, msg, sig); err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if err := testSvc.Verify(nil, msg, sig); err != nil {
		t.Fatalf("Verify with nil pub: %v", err)
	}

	now := time.Unix(1_700_000_000, 0)
	if err := testSvc.Redeem(msg, sig, now); err != nil {
		t.Fatalf("first Redeem: %v", err)
	}
	if err := testSvc.Redeem(msg, sig, now.Add(time.Minute)); !errors.Is(err, ErrTokenSpent) {
		t.Fatalf("second Redeem error = %v, want ErrTokenSpent", err)
	}
}

func TestRedeemTTLExpiry(t *testing.T) {
	svc, err := NewWithKey(testSvc.key, 10*time.Minute)
	if err != nil {
		t.Fatalf("NewWithKey: %v", err)
	}
	if svc.TTL() != 10*time.Minute {
		t.Fatalf("TTL = %v, want 10m", svc.TTL())
	}

	msg := []byte("rani-pass-v1|ttl-expiry")
	sig := issueOne(t, svc, msg)
	now := time.Unix(1_700_000_000, 0)

	if err := svc.Redeem(msg, sig, now); err != nil {
		t.Fatalf("Redeem: %v", err)
	}
	if err := svc.Redeem(msg, sig, now.Add(10*time.Minute-time.Nanosecond)); !errors.Is(err, ErrTokenSpent) {
		t.Fatalf("just before expiry error = %v, want ErrTokenSpent", err)
	}
	if err := svc.Redeem(msg, sig, now.Add(10*time.Minute)); err != nil {
		t.Fatalf("at expiry Redeem error = %v, want nil", err)
	}
	if err := svc.Redeem(msg, sig, now.Add(10*time.Minute)); !errors.Is(err, ErrTokenSpent) {
		t.Fatalf("re-spent error = %v, want ErrTokenSpent", err)
	}
}

func TestVerifyDoesNotMarkSpent(t *testing.T) {
	msg := []byte("rani-pass-v1|verify-only")
	sig := issueOne(t, testSvc, msg)
	now := time.Unix(1_700_000_100, 0)

	for i := 0; i < 2; i++ {
		if err := testSvc.Verify(testSvc.PublicKey(), msg, sig); err != nil {
			t.Fatalf("Verify #%d: %v", i+1, err)
		}
	}
	if err := testSvc.Redeem(msg, sig, now); err != nil {
		t.Fatalf("Redeem: %v", err)
	}
}

func TestTamperedTokenRejected(t *testing.T) {
	msg := []byte("rani-pass-v1|tamper-source")
	sig := issueOne(t, testSvc, msg)
	now := time.Unix(1_700_000_200, 0)

	badMsg := append([]byte(nil), msg...)
	badMsg[len(badMsg)-1] ^= 0x01
	if err := testSvc.Verify(testSvc.PublicKey(), badMsg, sig); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("Verify with tampered message error = %v, want ErrInvalidToken", err)
	}
	if err := testSvc.Redeem(badMsg, sig, now); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("Redeem with tampered message error = %v, want ErrInvalidToken", err)
	}

	badSig := append([]byte(nil), sig...)
	badSig[len(badSig)-1] ^= 0x01
	if err := testSvc.Verify(testSvc.PublicKey(), msg, badSig); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("Verify with tampered signature error = %v, want ErrInvalidToken", err)
	}
	if err := testSvc.Redeem(msg, badSig, now); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("Redeem with tampered signature error = %v, want ErrInvalidToken", err)
	}

	if err := testSvc.Redeem(msg, nil, now); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("Redeem with nil signature error = %v, want ErrInvalidToken", err)
	}

	// A signature for one message must not verify for another.
	otherMsg := []byte("rani-pass-v1|tamper-other")
	if err := testSvc.Verify(testSvc.PublicKey(), otherMsg, sig); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("Verify cross-message error = %v, want ErrInvalidToken", err)
	}

	// A different key must not verify the token either.
	otherKey, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatalf("generate other key: %v", err)
	}
	if err := testSvc.Verify(&otherKey.PublicKey, msg, sig); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("Verify with other public key error = %v, want ErrInvalidToken", err)
	}
}

func TestSameMessageIssuancesAreRandomized(t *testing.T) {
	msg := []byte("rani-pass-v1|randomized-signature")
	msgCopy := append([]byte(nil), msg...)

	sig1 := issueOne(t, testSvc, msgCopy)
	sig2 := issueOne(t, testSvc, msgCopy)
	if bytes.Equal(sig1, sig2) {
		t.Fatal("two issuances of the same message produced identical signatures")
	}
	if !bytes.Equal(msg, msgCopy) {
		t.Fatal("PrepareToken/Issue/Finalize mutated the caller's message")
	}

	pub := testSvc.PublicKey()
	if err := testSvc.Verify(pub, msg, sig1); err != nil {
		t.Fatalf("Verify sig1: %v", err)
	}
	if err := testSvc.Verify(pub, msg, sig2); err != nil {
		t.Fatalf("Verify sig2: %v", err)
	}

	// Spent tracking is keyed by the message hash, so redeeming either
	// signature spends the message for both.
	now := time.Unix(1_700_000_500, 0)
	if err := testSvc.Redeem(msg, sig1, now); err != nil {
		t.Fatalf("Redeem sig1: %v", err)
	}
	if err := testSvc.Redeem(msg, sig2, now); !errors.Is(err, ErrTokenSpent) {
		t.Fatalf("Redeem sig2 after sig1 error = %v, want ErrTokenSpent", err)
	}
}

func TestIssueRejectsMismatchedKey(t *testing.T) {
	otherKey, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatalf("generate other key: %v", err)
	}
	blinded, _, err := PrepareToken(testSvc.PublicKey(), []byte("rani-pass-v1|mismatch"))
	if err != nil {
		t.Fatalf("PrepareToken: %v", err)
	}
	if _, err := testSvc.Issue(&otherKey.PublicKey, blinded); !errors.Is(err, ErrKeyMismatch) {
		t.Fatalf("Issue mismatched key error = %v, want ErrKeyMismatch", err)
	}
	// Nil pub means "use the service key".
	if _, err := testSvc.Issue(nil, blinded); err != nil {
		t.Fatalf("Issue nil pub: %v", err)
	}
}

func TestEncodeDecodeToken(t *testing.T) {
	msg := []byte("rani-pass-v1|encoded")
	sig := issueOne(t, testSvc, msg)

	encoded := EncodeToken(msg, sig)
	if !strings.Contains(encoded, ".") {
		t.Fatalf("encoded token missing separator: %q", encoded)
	}
	gotMsg, gotSig, err := DecodeToken(encoded)
	if err != nil {
		t.Fatalf("DecodeToken: %v", err)
	}
	if !bytes.Equal(gotMsg, msg) || !bytes.Equal(gotSig, sig) {
		t.Fatalf("roundtrip mismatch")
	}
	if err := testSvc.Verify(testSvc.PublicKey(), gotMsg, gotSig); err != nil {
		t.Fatalf("Verify decoded: %v", err)
	}

	for _, bad := range []string{"", "abc", "a.b.c", ".abc", "abc.", "!!!.abc", "abc.!!!"} {
		if _, _, err := DecodeToken(bad); !errors.Is(err, ErrMalformedToken) {
			t.Fatalf("DecodeToken(%q) error = %v, want ErrMalformedToken", bad, err)
		}
	}
}

func TestIssueBatch(t *testing.T) {
	const n = 5
	tokens, err := testSvc.IssueBatch(n)
	if err != nil {
		t.Fatalf("IssueBatch: %v", err)
	}
	if len(tokens) != n {
		t.Fatalf("len(tokens) = %d, want %d", len(tokens), n)
	}

	now := time.Unix(1_700_000_300, 0)
	seen := make(map[string]bool, n)
	for i, raw := range tokens {
		s := string(raw)
		if seen[s] {
			t.Fatalf("token %d duplicates an earlier token", i)
		}
		seen[s] = true

		msg, sig, err := DecodeToken(s)
		if err != nil {
			t.Fatalf("token %d DecodeToken: %v", i, err)
		}
		if !strings.HasPrefix(string(msg), MessagePrefix) {
			t.Fatalf("token %d message = %q, want prefix %q", i, msg, MessagePrefix)
		}
		if err := testSvc.Redeem(msg, sig, now); err != nil {
			t.Fatalf("token %d Redeem: %v", i, err)
		}
		if err := testSvc.Redeem(msg, sig, now.Add(time.Second)); !errors.Is(err, ErrTokenSpent) {
			t.Fatalf("token %d second Redeem error = %v, want ErrTokenSpent", i, err)
		}
	}

	empty, err := testSvc.IssueBatch(0)
	if err != nil || len(empty) != 0 {
		t.Fatalf("IssueBatch(0) = (%d tokens, %v), want (0, nil)", len(empty), err)
	}
	if _, err := testSvc.IssueBatch(-1); err == nil {
		t.Fatalf("IssueBatch(-1) error = nil, want error")
	}
}

func TestNewWithKeyPersistsAndValidates(t *testing.T) {
	svc, err := NewWithKey(testSvc.key, 0)
	if err != nil {
		t.Fatalf("NewWithKey: %v", err)
	}
	if svc.TTL() != DefaultTTL {
		t.Fatalf("default TTL = %v, want %v", svc.TTL(), DefaultTTL)
	}

	// A token issued by the original service is accepted by a service rebuilt
	// from the same key, which is how a restarted server keeps working.
	msg := []byte("rani-pass-v1|reloaded-key")
	sig := issueOne(t, testSvc, msg)
	if err := svc.Redeem(msg, sig, time.Unix(1_700_000_400, 0)); err != nil {
		t.Fatalf("Redeem on reloaded service: %v", err)
	}

	if _, err := NewWithKey(nil, time.Hour); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("NewWithKey(nil) error = %v, want ErrInvalidKey", err)
	}
	bad := &rsa.PrivateKey{}
	if _, err := NewWithKey(bad, time.Hour); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("NewWithKey(empty key) error = %v, want ErrInvalidKey", err)
	}
}

func TestHelperEdgeCases(t *testing.T) {
	if _, _, err := PrepareToken(nil, []byte("x")); !errors.Is(err, ErrNilPublicKey) {
		t.Fatalf("PrepareToken(nil) error = %v, want ErrNilPublicKey", err)
	}
	if _, err := FinalizeToken(nil, []byte("x")); err == nil {
		t.Fatalf("FinalizeToken(nil) error = nil, want error")
	}
	blinded, state, err := PrepareToken(testSvc.PublicKey(), []byte("rani-pass-v1|edge"))
	if err != nil {
		t.Fatalf("PrepareToken: %v", err)
	}
	if _, err := FinalizeToken(state, blinded[:10]); err == nil {
		t.Fatalf("FinalizeToken with short blind signature error = nil, want error")
	}
}
