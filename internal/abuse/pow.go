// Package abuse implements self-hosted anti-abuse primitives: adaptive
// proof-of-work challenges, a No-JS arithmetic CAPTCHA, and an in-memory
// token-bucket rate limiter.
package abuse

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strconv"
	"time"
)

const (
	// DefaultDifficulty is the default number of leading zero hex nibbles.
	DefaultDifficulty = 3
	// DefaultPoWTTL is the default challenge lifetime.
	DefaultPoWTTL = 120 * time.Second
)

var (
	ErrPoWExpired      = errors.New("abuse: challenge expired")
	ErrPoWBadSignature = errors.New("abuse: invalid challenge signature")
	ErrPoWBadNonce     = errors.New("abuse: invalid nonce")
	ErrPoWBadChallenge = errors.New("abuse: invalid challenge")
	ErrPoWUnsolved     = errors.New("abuse: challenge not solved")
)

// PoW issues and verifies SHA-256 proof-of-work challenges. Difficulty is the
// number of leading zero hex nibbles required in hex(SHA-256(id + ":" + nonce)).
type PoW struct {
	Secret     []byte
	Difficulty int
	TTL        time.Duration
}

// Challenge is an issued, server-signed proof-of-work challenge.
type Challenge struct {
	ID         string `json:"id"`
	Difficulty int    `json:"difficulty"`
	ExpiresAt  int64  `json:"expires_at"`
	Sig        string `json:"sig"`
}

func (p *PoW) difficulty() int {
	if p.Difficulty <= 0 {
		return DefaultDifficulty
	}
	return p.Difficulty
}

func (p *PoW) ttl() time.Duration {
	if p.TTL <= 0 {
		return DefaultPoWTTL
	}
	return p.TTL
}

func (p *PoW) sign(id string, difficulty int, expiresAt int64) string {
	mac := hmac.New(sha256.New, p.Secret)
	fmt.Fprintf(mac, "%s|%d|%d", id, difficulty, expiresAt)
	return hex.EncodeToString(mac.Sum(nil))
}

// Issue creates a fresh challenge valid until now + TTL.
func (p *PoW) Issue(now time.Time) Challenge {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic("abuse: crypto/rand failed: " + err.Error())
	}
	id := hex.EncodeToString(raw[:])
	difficulty := p.difficulty()
	expiresAt := now.Add(p.ttl()).Unix()
	return Challenge{
		ID:         id,
		Difficulty: difficulty,
		ExpiresAt:  expiresAt,
		Sig:        p.sign(id, difficulty, expiresAt),
	}
}

// leadingZeroHexNibbles counts leading '0' characters in a lowercase hex digest.
func leadingZeroHexNibbles(digestHex string) int {
	n := 0
	for n < len(digestHex) && digestHex[n] == '0' {
		n++
	}
	return n
}

// Verify checks expiry, signature, nonce syntax, and proof of work.
func (p *PoW) Verify(now time.Time, ch Challenge, nonce string) error {
	if ch.ID == "" || ch.Difficulty < 0 {
		return ErrPoWBadChallenge
	}
	if now.Unix() > ch.ExpiresAt {
		return ErrPoWExpired
	}
	expected := p.sign(ch.ID, ch.Difficulty, ch.ExpiresAt)
	if len(ch.Sig) != len(expected) || subtle.ConstantTimeCompare([]byte(ch.Sig), []byte(expected)) != 1 {
		return ErrPoWBadSignature
	}
	if len(nonce) < 1 || len(nonce) > 64 {
		return ErrPoWBadNonce
	}
	for i := 0; i < len(nonce); i++ {
		if nonce[i] < 0x20 || nonce[i] > 0x7e {
			return ErrPoWBadNonce
		}
	}
	sum := sha256.Sum256([]byte(ch.ID + ":" + nonce))
	if leadingZeroHexNibbles(hex.EncodeToString(sum[:])) < ch.Difficulty {
		return ErrPoWUnsolved
	}
	return nil
}

// Solve brute-forces a nonce for ch. It is intended for tests and CLI tools.
func (p *PoW) Solve(ch Challenge) string {
	nonce, _ := p.SolveContext(context.Background(), ch)
	return nonce
}

// SolveContext is like Solve but stops early if ctx is cancelled.
func (p *PoW) SolveContext(ctx context.Context, ch Challenge) (string, error) {
	prefix := ch.ID + ":"
	for i := uint64(0); ; i++ {
		if i&0xffff == 0 {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			default:
			}
		}
		nonce := strconv.FormatUint(i, 10)
		sum := sha256.Sum256([]byte(prefix + nonce))
		if leadingZeroHexNibbles(hex.EncodeToString(sum[:])) >= ch.Difficulty {
			return nonce, nil
		}
	}
}

// Scale returns an adaptive PoW difficulty: base when the current post rate is
// at or below threshold, otherwise base increased by 1..3 steps as the rate
// exceeds threshold by 2x, 4x, and 8x or more.
func Scale(base, postsPerMin, threshold int) int {
	if threshold <= 0 || postsPerMin <= threshold {
		return base
	}
	extra := int(math.Ceil(math.Log2(float64(postsPerMin) / float64(threshold))))
	if extra < 1 {
		extra = 1
	}
	if extra > 3 {
		extra = 3
	}
	return base + extra
}
