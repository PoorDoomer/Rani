package abuse

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"time"
)

func toArabicDigits(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune('\u0660' + (r - '0'))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func toExtendedArabicDigits(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune('\u06F0' + (r - '0'))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func TestCaptchaIssueAndVerify(t *testing.T) {
	c := &Captcha{Secret: []byte("captcha-secret"), TTL: 120 * time.Second}
	now := time.Unix(1_700_000_000, 0)

	token, a, b := c.Issue(now)
	if a < 2 || a > 9 || b < 2 || b > 9 {
		t.Fatalf("operands out of range: %d, %d", a, b)
	}
	if token == "" || strings.ContainsAny(token, "+/=") {
		t.Fatalf("token is not unpadded base64url: %q", token)
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		t.Fatalf("token is not base64url: %v", err)
	}
	wantPrefix := fmt.Sprintf("%d:%d:%d:", a, b, now.Add(120*time.Second).Unix())
	if !strings.HasPrefix(string(raw), wantPrefix) {
		t.Fatalf("token payload = %q, want prefix %q", raw, wantPrefix)
	}

	sum := fmt.Sprintf("%d", a+b)
	if !c.Verify(now, token, sum) {
		t.Fatalf("Western answer %q rejected", sum)
	}
	if !c.Verify(now, token, "  "+sum+" ") {
		t.Fatalf("padded answer %q rejected", sum)
	}
	if !c.Verify(now, token, toArabicDigits(sum)) {
		t.Fatalf("Arabic-Indic answer %q rejected", toArabicDigits(sum))
	}
	if !c.Verify(now, token, toExtendedArabicDigits(sum)) {
		t.Fatalf("Extended Arabic-Indic answer %q rejected", toExtendedArabicDigits(sum))
	}
	// Valid at expiry second, invalid one second after.
	if !c.Verify(time.Unix(now.Add(120*time.Second).Unix(), 0), token, sum) {
		t.Fatal("token rejected at exact expiry")
	}
	if c.Verify(time.Unix(now.Add(121*time.Second).Unix(), 0), token, sum) {
		t.Fatal("expired token accepted")
	}

	// Wrong answers.
	wrong := fmt.Sprintf("%d", a+b+1)
	for _, ans := range []string{wrong, "", "abc", sum + "x", "-" + sum, "1.5"} {
		if c.Verify(now, token, ans) {
			t.Fatalf("invalid answer %q accepted", ans)
		}
	}
	// Mixed digits are fine too.
	mixed := toArabicDigits(sum[:1]) + sum[1:]
	if !c.Verify(now, token, mixed) {
		t.Fatalf("mixed digit answer %q rejected", mixed)
	}
}

func TestCaptchaTampering(t *testing.T) {
	c := &Captcha{Secret: []byte("captcha-secret"), TTL: 120 * time.Second}
	now := time.Unix(1_700_000_000, 0)
	token, a, b := c.Issue(now)
	sum := fmt.Sprintf("%d", a+b)

	// Tampered payload keeps a valid shape but breaks the MAC.
	exp := now.Add(120 * time.Second).Unix()
	forged := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%d:%d:%d:%s", a, b, exp+100, c.sign(a, b, exp))))
	if c.Verify(now, forged, sum) {
		t.Fatal("forged expiry with stale signature accepted")
	}
	forged = base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%d:%d:%d:%s", a, b, exp, c.sign(a, b, exp)[:32])))
	if c.Verify(now, forged, sum) {
		t.Fatal("short signature accepted")
	}
	for _, bad := range []string{"", "not base64!!", "Zm9v", base64.RawURLEncoding.EncodeToString([]byte("1:2:3:4")), token + "x"} {
		if c.Verify(now, bad, sum) {
			t.Fatalf("malformed token %q accepted", bad)
		}
	}
	// Wrong server secret rejects valid-looking tokens.
	other := &Captcha{Secret: []byte("other-secret"), TTL: 120 * time.Second}
	if other.Verify(now, token, sum) {
		t.Fatal("token from another secret accepted")
	}
	// A token signed by another instance with the same secret works.
	same := &Captcha{Secret: []byte("captcha-secret"), TTL: 120 * time.Second}
	if !same.Verify(now, token, sum) {
		t.Fatal("token with matching secret rejected")
	}
}

func TestQuestionAr(t *testing.T) {
	got := QuestionAr(3, 7)
	want := "شحال كاين 3 + 7 ؟"
	if got != want {
		t.Fatalf("QuestionAr = %q, want %q", got, want)
	}
}
