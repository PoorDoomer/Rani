package staffauth

import (
	"encoding/base32"
	"net/url"
	"strings"
	"testing"
	"time"
)

const rfcSecret = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ" // base32("12345678901234567890")

func TestGenerateTOTPSecret(t *testing.T) {
	a, err := GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("GenerateTOTPSecret: %v", err)
	}
	b, err := GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("GenerateTOTPSecret: %v", err)
	}
	if a == b {
		t.Fatal("GenerateTOTPSecret returned the same secret twice")
	}
	if len(a) != 32 {
		t.Fatalf("secret length = %d, want 32 base32 chars for 20 bytes", len(a))
	}
	if strings.ContainsAny(a, "= \t\n") {
		t.Fatalf("secret contains padding or whitespace: %q", a)
	}
	raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(a)
	if err != nil {
		t.Fatalf("generated secret is not valid base32: %v", err)
	}
	if len(raw) != 20 {
		t.Fatalf("decoded secret length = %d, want 20", len(raw))
	}

	code, err := TotpCode(a, time.Unix(1_700_000_000, 0))
	if err != nil {
		t.Fatalf("TotpCode with generated secret: %v", err)
	}
	if len(code) != 6 {
		t.Fatalf("code = %q, want 6 digits", code)
	}
	if !VerifyTOTP(a, code, time.Unix(1_700_000_000, 0), 1) {
		t.Fatal("VerifyTOTP rejected a fresh code from the generated secret")
	}
}

// TestTOTPRFC6238Vectors uses the RFC 6238 Appendix B SHA-1 test vectors. The
// RFC prints 8-digit codes; this implementation emits 6 digits, so the expected
// values are the last 6 digits of each vector.
func TestTOTPRFC6238Vectors(t *testing.T) {
	vectors := []struct {
		unix int64
		want string
	}{
		{59, "287082"},          // 94287082
		{1111111109, "081804"},  // 07081804
		{1111111111, "050471"},  // 14050471
		{1234567890, "005924"},  // 89005924
		{2000000000, "279037"},  // 69279037
		{20000000000, "353130"}, // 65353130
	}
	for _, v := range vectors {
		got, err := TotpCode(rfcSecret, time.Unix(v.unix, 0))
		if err != nil {
			t.Fatalf("TotpCode(%d): %v", v.unix, err)
		}
		if got != v.want {
			t.Errorf("TotpCode(%d) = %q, want %q", v.unix, got, v.want)
		}
		if !VerifyTOTP(rfcSecret, v.want, time.Unix(v.unix, 0), 1) {
			t.Errorf("VerifyTOTP rejected RFC code %q at t=%d", v.want, v.unix)
		}
	}
}

func TestTotpCodeDeterminismAndNormalization(t *testing.T) {
	ts := time.Unix(1111111111, 0) // one second into its 30s step
	base, err := TotpCode(rfcSecret, ts)
	if err != nil {
		t.Fatalf("TotpCode: %v", err)
	}
	// Same 30-second step (offset within the period) yields the same code.
	same, err := TotpCode(rfcSecret, ts.Add(20*time.Second))
	if err != nil {
		t.Fatalf("TotpCode: %v", err)
	}
	if same != base {
		t.Fatalf("code changed inside the same 30s step: %q vs %q", same, base)
	}
	// Next step yields a different code.
	next, err := TotpCode(rfcSecret, ts.Add(30*time.Second))
	if err != nil {
		t.Fatalf("TotpCode: %v", err)
	}
	if next == base {
		t.Fatalf("code did not change between steps: %q", base)
	}

	// Lowercase, spaces, and padding in the secret are tolerated.
	variants := []string{
		strings.ToLower(rfcSecret),
		rfcSecret + "======",
		rfcSecret[:8] + " " + rfcSecret[8:],
	}
	for _, secret := range variants {
		got, err := TotpCode(secret, ts)
		if err != nil {
			t.Fatalf("TotpCode(%q): %v", secret, err)
		}
		if got != base {
			t.Fatalf("TotpCode(%q) = %q, want %q", secret, got, base)
		}
		if !VerifyTOTP(secret, base, ts, 0) {
			t.Fatalf("VerifyTOTP rejected code with secret variant %q", secret)
		}
	}
}

func TestVerifyTOTPSkewAndFormatting(t *testing.T) {
	now := time.Unix(1234567890, 17)

	prev, err := TotpCode(rfcSecret, now.Add(-30*time.Second))
	if err != nil {
		t.Fatalf("TotpCode(prev): %v", err)
	}
	cur, err := TotpCode(rfcSecret, now)
	if err != nil {
		t.Fatalf("TotpCode(cur): %v", err)
	}
	next, err := TotpCode(rfcSecret, now.Add(30*time.Second))
	if err != nil {
		t.Fatalf("TotpCode(next): %v", err)
	}
	far, err := TotpCode(rfcSecret, now.Add(60*time.Second))
	if err != nil {
		t.Fatalf("TotpCode(far): %v", err)
	}

	if !VerifyTOTP(rfcSecret, cur, now, 0) {
		t.Fatal("current code rejected with skew 0")
	}
	if VerifyTOTP(rfcSecret, prev, now, 0) {
		t.Fatal("previous code accepted with skew 0")
	}
	if VerifyTOTP(rfcSecret, next, now, 0) {
		t.Fatal("next code accepted with skew 0")
	}

	for _, skew := range []int{1, 2} {
		if !VerifyTOTP(rfcSecret, prev, now, skew) {
			t.Fatalf("previous code rejected with skew %d", skew)
		}
		if !VerifyTOTP(rfcSecret, cur, now, skew) {
			t.Fatalf("current code rejected with skew %d", skew)
		}
		if !VerifyTOTP(rfcSecret, next, now, skew) {
			t.Fatalf("next code rejected with skew %d", skew)
		}
	}
	if VerifyTOTP(rfcSecret, far, now, 1) {
		t.Fatal("code two steps ahead accepted with skew 1")
	}
	if !VerifyTOTP(rfcSecret, far, now, 2) {
		t.Fatal("code two steps ahead rejected with skew 2")
	}
	if VerifyTOTP(rfcSecret, prev, now, -1) {
		t.Fatal("previous code accepted with negative skew (clamped to 0)")
	}

	// Spaces inside the user-entered code are ignored.
	spaced := cur[:3] + " " + cur[3:]
	if !VerifyTOTP(rfcSecret, spaced, now, 0) {
		t.Fatalf("VerifyTOTP rejected spaced code %q", spaced)
	}

	badCodes := []string{
		"",
		"12345",
		"1234567",
		"12345a",
		"12 34 5",
		"  ",
		"-12345",
		"١٢٣٤٥٦", // non-ASCII digits must be rejected
	}
	for _, code := range badCodes {
		if VerifyTOTP(rfcSecret, code, now, 1) {
			t.Errorf("VerifyTOTP accepted malformed code %q", code)
		}
	}

	// A digit-flipped code must not verify.
	flipped := []byte(cur)
	if flipped[5] == '9' {
		flipped[5] = '0'
	} else {
		flipped[5]++
	}
	if VerifyTOTP(rfcSecret, string(flipped), now, 1) {
		t.Fatalf("VerifyTOTP accepted wrong code %q (correct is %q)", flipped, cur)
	}
}

func TestTOTPInvalidSecret(t *testing.T) {
	now := time.Unix(1234567890, 0)
	for _, secret := range []string{"", "   ", "!!!not-base32!!!", "A", "========"} {
		if _, err := TotpCode(secret, now); err == nil {
			t.Errorf("TotpCode(%q) error = nil, want error", secret)
		}
		if VerifyTOTP(secret, "123456", now, 1) {
			t.Errorf("VerifyTOTP accepted invalid secret %q", secret)
		}
	}
}

func TestOtpauthURL(t *testing.T) {
	got := OtpauthURL("Rani", "alice@example.com", rfcSecret)
	if !strings.HasPrefix(got, "otpauth://totp/") {
		t.Fatalf("OtpauthURL = %q, want otpauth://totp/ prefix", got)
	}
	u, err := url.Parse(got)
	if err != nil {
		t.Fatalf("url.Parse: %v", err)
	}
	if u.Scheme != "otpauth" || u.Host != "totp" {
		t.Fatalf("scheme/host = %q/%q, want otpauth/totp", u.Scheme, u.Host)
	}
	if want := "/Rani:alice@example.com"; u.Path != want {
		t.Fatalf("path = %q, want %q", u.Path, want)
	}
	q := u.Query()
	wantQuery := map[string]string{
		"secret":    rfcSecret,
		"issuer":    "Rani",
		"algorithm": "SHA1",
		"digits":    "6",
		"period":    "30",
	}
	for k, want := range wantQuery {
		if v := q.Get(k); v != want {
			t.Errorf("query %q = %q, want %q", k, v, want)
		}
	}

	// No issuer: label is just the account and no issuer parameter is emitted.
	got = OtpauthURL("", "bob", rfcSecret)
	u, err = url.Parse(got)
	if err != nil {
		t.Fatalf("url.Parse(no issuer): %v", err)
	}
	if u.Path != "/bob" {
		t.Fatalf("path = %q, want /bob", u.Path)
	}
	if u.Query().Has("issuer") {
		t.Fatalf("unexpected issuer query parameter in %q", got)
	}
}
