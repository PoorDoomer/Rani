package abuse

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"
)

func testPoW(difficulty int) *PoW {
	return &PoW{Secret: []byte("pow-test-secret"), Difficulty: difficulty, TTL: 120 * time.Second}
}

func TestPoWIssue(t *testing.T) {
	p := &PoW{Secret: []byte("s")}
	now := time.Unix(1_700_000_000, 0)
	ch := p.Issue(now)

	if len(ch.ID) != 32 {
		t.Fatalf("ID length = %d (%q), want 32 hex chars", len(ch.ID), ch.ID)
	}
	if _, err := hex.DecodeString(ch.ID); err != nil {
		t.Fatalf("ID is not hex: %v", err)
	}
	if ch.Difficulty != DefaultDifficulty {
		t.Fatalf("difficulty = %d, want %d", ch.Difficulty, DefaultDifficulty)
	}
	if ch.ExpiresAt != now.Add(DefaultPoWTTL).Unix() {
		t.Fatalf("expires = %d, want %d", ch.ExpiresAt, now.Add(DefaultPoWTTL).Unix())
	}
	wantSig := p.sign(ch.ID, ch.Difficulty, ch.ExpiresAt)
	if ch.Sig != wantSig || len(ch.Sig) != 64 {
		t.Fatalf("sig = %q, want %q", ch.Sig, wantSig)
	}
	if ch2 := p.Issue(now); ch2.ID == ch.ID {
		t.Fatal("challenge IDs should be unique")
	}
}

func TestPoWValidAndInvalid(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	for _, difficulty := range []int{1, 3, 4} {
		p := testPoW(difficulty)
		ch := p.Issue(now)
		nonce := p.Solve(ch)
		sum := sha256.Sum256([]byte(ch.ID + ":" + nonce))
		if got := leadingZeroHexNibbles(hex.EncodeToString(sum[:])); got < difficulty {
			t.Fatalf("difficulty %d: solved nonce has only %d leading zeros", difficulty, got)
		}
		if err := p.Verify(now, ch, nonce); err != nil {
			t.Fatalf("difficulty %d: valid solution rejected: %v", difficulty, err)
		}
		// Valid at the exact expiry second, expired one second later.
		if err := p.Verify(time.Unix(ch.ExpiresAt, 0), ch, nonce); err != nil {
			t.Fatalf("difficulty %d: exact-expiry rejected: %v", difficulty, err)
		}
		if err := p.Verify(time.Unix(ch.ExpiresAt+1, 0), ch, nonce); !errors.Is(err, ErrPoWExpired) {
			t.Fatalf("difficulty %d: expiry error = %v, want ErrPoWExpired", difficulty, err)
		}
		// Wrong nonce.
		if err := p.Verify(now, ch, nonce+"x"); !errors.Is(err, ErrPoWUnsolved) && !errors.Is(err, ErrPoWBadNonce) {
			t.Fatalf("difficulty %d: wrong nonce error = %v, want unsolved", difficulty, err)
		}
	}
}

func TestPoWRejectsBadInput(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	p := testPoW(2)
	ch := p.Issue(now)
	nonce := p.Solve(ch)

	// Empty, too long, and control-char nonces.
	if err := p.Verify(now, ch, ""); !errors.Is(err, ErrPoWBadNonce) {
		t.Fatalf("empty nonce: %v", err)
	}
	if err := p.Verify(now, ch, strings.Repeat("a", 65)); !errors.Is(err, ErrPoWBadNonce) {
		t.Fatalf("long nonce: %v", err)
	}
	if err := p.Verify(now, ch, "abc\x00def"); !errors.Is(err, ErrPoWBadNonce) {
		t.Fatalf("control nonce: %v", err)
	}
	if err := p.Verify(now, ch, "abc\ndef"); !errors.Is(err, ErrPoWBadNonce) {
		t.Fatalf("newline nonce: %v", err)
	}
	// 64 printable chars are syntactically allowed.
	if err := p.Verify(now, ch, strings.Repeat("a", 64)); !errors.Is(err, ErrPoWUnsolved) {
		t.Fatalf("64-char nonce: %v", err)
	}

	// Tampered challenge fields.
	tamperedID := ch
	tamperedID.ID = strings.Repeat("0", 32)
	if err := p.Verify(now, tamperedID, nonce); !errors.Is(err, ErrPoWBadSignature) {
		t.Fatalf("tampered ID: %v", err)
	}
	tamperedDiff := ch
	tamperedDiff.Difficulty = 1
	if err := p.Verify(now, tamperedDiff, nonce); !errors.Is(err, ErrPoWBadSignature) {
		t.Fatalf("tampered difficulty: %v", err)
	}
	tamperedExp := ch
	tamperedExp.ExpiresAt += 10
	if err := p.Verify(now, tamperedExp, nonce); !errors.Is(err, ErrPoWBadSignature) {
		t.Fatalf("tampered expiry: %v", err)
	}
	tamperedSig := ch
	if tamperedSig.Sig[0] == '0' {
		tamperedSig.Sig = "1" + tamperedSig.Sig[1:]
	} else {
		tamperedSig.Sig = "0" + tamperedSig.Sig[1:]
	}
	if err := p.Verify(now, tamperedSig, nonce); !errors.Is(err, ErrPoWBadSignature) {
		t.Fatalf("tampered sig: %v", err)
	}

	// Signature from another server secret is rejected.
	other := &PoW{Secret: []byte("other-secret"), Difficulty: 2, TTL: 120 * time.Second}
	otherCh := other.Issue(now)
	if err := p.Verify(now, otherCh, other.Solve(otherCh)); !errors.Is(err, ErrPoWBadSignature) {
		t.Fatalf("foreign challenge: %v", err)
	}

	// Custom difficulty and TTL are honored.
	custom := &PoW{Secret: []byte("s"), Difficulty: 5, TTL: 30 * time.Second}
	customCh := custom.Issue(now)
	if customCh.Difficulty != 5 || customCh.ExpiresAt != now.Add(30*time.Second).Unix() {
		t.Fatalf("custom challenge = %+v", customCh)
	}
}

func TestPoWSolveContextCancel(t *testing.T) {
	p := testPoW(8) // Far too hard to finish before cancellation.
	now := time.Unix(1_700_000_000, 0)
	ch := p.Issue(now)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := p.SolveContext(ctx, ch); !errors.Is(err, context.Canceled) {
		t.Fatalf("SolveContext error = %v, want context.Canceled", err)
	}
}

func TestScale(t *testing.T) {
	tests := []struct {
		base, posts, threshold, want int
	}{
		{3, 0, 10, 3},
		{3, 5, 10, 3},
		{3, 10, 10, 3},
		{3, 11, 10, 4},
		{3, 20, 10, 4},
		{3, 21, 10, 5},
		{3, 40, 10, 5},
		{3, 80, 10, 6},
		{3, 81, 10, 6},
		{3, 800, 10, 6},
		{2, 25, 5, 5},
		{4, 100, 10, 7},
		{3, 100, 0, 3},
	}
	for _, tc := range tests {
		if got := Scale(tc.base, tc.posts, tc.threshold); got != tc.want {
			t.Errorf("Scale(%d, %d, %d) = %d, want %d", tc.base, tc.posts, tc.threshold, got, tc.want)
		}
	}
	// Never exceeds base+3.
	if got := Scale(3, 1_000_000, 1); got != 6 {
		t.Errorf("Scale flood = %d, want 6", got)
	}
}
