package staffauth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // RFC 6238 default TOTP authenticators use HMAC-SHA1.
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode"
)

const (
	totpSecretBytes = 20
	totpPeriod      = 30 * time.Second
	totpDigits      = 6
)

// ErrInvalidTOTPSecret is returned when a base32 TOTP secret cannot be decoded.
var ErrInvalidTOTPSecret = errors.New("staffauth: invalid TOTP secret")

var totpBase32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// GenerateTOTPSecret returns 20 random bytes encoded as unpadded uppercase
// base32, suitable for use with authenticator apps.
func GenerateTOTPSecret() (string, error) {
	raw := make([]byte, totpSecretBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("staffauth: generate TOTP secret: %w", err)
	}
	return totpBase32.EncodeToString(raw), nil
}

// decodeTOTPSecret accepts base32 secrets with optional whitespace, lowercase
// letters, and optional trailing '=' padding.
func decodeTOTPSecret(secret string) ([]byte, error) {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, secret)
	cleaned = strings.ToUpper(strings.TrimRight(cleaned, "="))
	if cleaned == "" {
		return nil, ErrInvalidTOTPSecret
	}
	key, err := totpBase32.DecodeString(cleaned)
	if err != nil || len(key) == 0 {
		return nil, ErrInvalidTOTPSecret
	}
	return key, nil
}

// totpMod holds powers of ten for dynamic truncation, avoiding math.Pow
// floating-point inaccuracies. totpMod[n] == 10^n.
var totpMod = [...]uint32{
	1, 10, 100, 1000, 10000, 100000, 1000000, 10000000, 100000000, 1000000000,
}

// hotpCode computes an HMAC-SHA1 HOTP value for the given counter.
func hotpCode(key []byte, counter uint64, digits int) string {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], counter)

	mac := hmac.New(sha1.New, key)
	mac.Write(buf[:])
	sum := mac.Sum(nil)

	offset := sum[len(sum)-1] & 0x0f
	truncated := (uint32(sum[offset])&0x7f)<<24 |
		uint32(sum[offset+1])<<16 |
		uint32(sum[offset+2])<<8 |
		uint32(sum[offset+3])
	if digits > 0 && digits < len(totpMod) {
		truncated %= totpMod[digits]
	}
	return fmt.Sprintf("%0*d", digits, truncated)
}

// TotpCode returns the 6-digit RFC 6238 TOTP code for secret at time t. The
// secret is base32 (with or without padding).
func TotpCode(secret string, t time.Time) (string, error) {
	key, err := decodeTOTPSecret(secret)
	if err != nil {
		return "", err
	}
	unix := t.Unix()
	if unix < 0 {
		return "", fmt.Errorf("staffauth: TOTP time before Unix epoch")
	}
	counter := uint64(unix / int64(totpPeriod/time.Second))
	return hotpCode(key, counter, totpDigits), nil
}

// VerifyTOTP reports whether code is a valid 6-digit TOTP code for secret at
// now, allowing skewSteps time steps before and after now (skewSteps=1 accepts
// -1, 0, and +1). Spaces in code are ignored. All candidate counters are
// checked in constant time and compared with subtle.ConstantTimeCompare.
func VerifyTOTP(secret, code string, now time.Time, skewSteps int) bool {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, code)
	if len(cleaned) != totpDigits {
		return false
	}
	for i := 0; i < len(cleaned); i++ {
		if cleaned[i] < '0' || cleaned[i] > '9' {
			return false
		}
	}
	key, err := decodeTOTPSecret(secret)
	if err != nil {
		return false
	}
	if skewSteps < 0 {
		skewSteps = 0
	}
	unix := now.Unix()
	if unix < 0 {
		return false
	}

	baseCounter := unix / int64(totpPeriod/time.Second)
	codeBytes := []byte(cleaned)
	matched := 0
	for step := -skewSteps; step <= skewSteps; step++ {
		counter := baseCounter + int64(step)
		if counter < 0 {
			continue
		}
		candidate := hotpCode(key, uint64(counter), totpDigits)
		matched |= subtle.ConstantTimeCompare([]byte(candidate), codeBytes)
	}
	return matched == 1
}

// OtpauthURL builds an otpauth://totp/ provisioning URI for authenticator apps.
func OtpauthURL(issuer, account, secret string) string {
	label := url.PathEscape(account)
	if issuer != "" {
		label = url.PathEscape(issuer) + ":" + url.PathEscape(account)
	}
	q := url.Values{}
	q.Set("secret", secret)
	if issuer != "" {
		q.Set("issuer", issuer)
	}
	q.Set("algorithm", "SHA1")
	q.Set("digits", "6")
	q.Set("period", "30")
	return "otpauth://totp/" + label + "?" + q.Encode()
}
