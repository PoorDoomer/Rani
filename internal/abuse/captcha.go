package abuse

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"
)

// DefaultCaptchaTTL is the default CAPTCHA token lifetime.
const DefaultCaptchaTTL = 300 * time.Second

// Captcha issues and verifies stateless, No-JS-friendly arithmetic CAPTCHAs.
type Captcha struct {
	Secret []byte
	TTL    time.Duration
}

func (c *Captcha) ttl() time.Duration {
	if c.TTL <= 0 {
		return DefaultCaptchaTTL
	}
	return c.TTL
}

func (c *Captcha) sign(a, b int, expiresAt int64) string {
	mac := hmac.New(sha256.New, c.Secret)
	fmt.Fprintf(mac, "%d:%d:%d", a, b, expiresAt)
	return hex.EncodeToString(mac.Sum(nil))
}

// Issue creates a new CAPTCHA. It returns an opaque token, the two small
// integers (2..9) to add, and their sum as the expected answer.
func (c *Captcha) Issue(now time.Time) (token string, a, b int) {
	a = randSmall()
	b = randSmall()
	expiresAt := now.Add(c.ttl()).Unix()
	payload := fmt.Sprintf("%d:%d:%d:%s", a, b, expiresAt, c.sign(a, b, expiresAt))
	token = base64.RawURLEncoding.EncodeToString([]byte(payload))
	return token, a, b
}

func randSmall() int {
	n, err := rand.Int(rand.Reader, big.NewInt(8))
	if err != nil {
		panic("abuse: crypto/rand failed: " + err.Error())
	}
	return int(n.Int64()) + 2
}

// Verify checks the token signature and expiry, then compares the submitted
// answer (Western or Arabic-Indic digits) with a + b.
func (c *Captcha) Verify(now time.Time, token, answer string) bool {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return false
	}
	parts := strings.Split(string(raw), ":")
	if len(parts) != 4 {
		return false
	}
	a, err1 := strconv.Atoi(parts[0])
	b, err2 := strconv.Atoi(parts[1])
	expiresAt, err3 := strconv.ParseInt(parts[2], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return false
	}
	if a < 2 || a > 9 || b < 2 || b > 9 {
		return false
	}
	expected := c.sign(a, b, expiresAt)
	if len(parts[3]) != len(expected) || subtle.ConstantTimeCompare([]byte(parts[3]), []byte(expected)) != 1 {
		return false
	}
	if now.Unix() > expiresAt {
		return false
	}
	got, ok := parseAnswer(answer)
	if !ok {
		return false
	}
	return got == a+b
}

// parseAnswer parses a non-negative integer written with Western digits,
// Arabic-Indic digits (٠-٩), or Extended Arabic-Indic digits (۰-۹).
func parseAnswer(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r >= '\u0660' && r <= '\u0669': // ٠..٩
			b.WriteRune('0' + (r - '\u0660'))
		case r >= '\u06F0' && r <= '\u06F9': // ۰..۹
			b.WriteRune('0' + (r - '\u06F0'))
		default:
			return 0, false
		}
	}
	n, err := strconv.Atoi(b.String())
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

// QuestionAr renders the Darija arithmetic question for a and b.
func QuestionAr(a, b int) string {
	return fmt.Sprintf("شحال كاين %d + %d ؟", a, b)
}
