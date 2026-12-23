package web

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/PoorDoomer/Rani/internal/domain"
	"github.com/PoorDoomer/Rani/internal/staffauth"
)

func TestStaffLoginModerationAndModlog(t *testing.T) {
	e := newTestEnv(t, true)
	// Create one anonymous thread.
	_, page := e.get("/b/")
	tok := e.tokens(page)
	_, body := e.postMultipart("/b/threads", map[string]string{
		"csrf_token": tok.csrf, "subject": "سبام", "comment": "محتوى للتحقق",
		"captcha_token": tok.captchaToken, "captcha_answer": tok.captchaAnswer,
	}, "", "", nil)
	if !strings.Contains(body, "سبام") {
		t.Fatalf("thread setup failed")
	}
	// Create a staff account with TOTP.
	hash, err := staffauth.HashPassword("very-secure-password-123")
	if err != nil {
		t.Fatal(err)
	}
	secret, err := staffauth.GenerateTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	u := &domain.StaffUser{Username: "hamza", Role: "mod", PasswordHash: hash, TOTPSecret: secret, TOTPEnabled: true}
	if err := e.st.CreateStaff(context.Background(), u); err != nil {
		t.Fatalf("create staff: %v", err)
	}
	// Login.
	_, loginPage := e.get("/staff/login")
	csrfM := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`).FindStringSubmatch(loginPage)
	if csrfM == nil {
		t.Fatalf("no csrf in staff login page")
	}
	loginCSRF := csrfM[1]
	code, err := staffauth.TotpCode(secret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	status, queue := e.postForm("/staff/login", url.Values{
		"csrf_token": {loginCSRF}, "username": {"hamza"}, "password": {"very-secure-password-123"}, "totp": {code},
	})
	if status != 200 || !strings.Contains(queue, "لوحة الإشراف") {
		t.Fatalf("staff login failed status=%d", status)
	}
	// Delete the thread via mod action.
	status, after := e.postForm("/staff/action", url.Values{
		"csrf_token": {loginCSRF}, "action": {"delete"}, "board": {"b"}, "post_no": {"1"},
		"thread_id": {"1"}, "reason": {"سبام متكرر"},
	})
	if status != 200 || !strings.Contains(after, "تحيدت المشاركة") {
		t.Fatalf("staff delete failed status=%d", status)
	}
	codeGet, _ := e.get("/b/thread/1")
	if codeGet != 404 {
		t.Fatalf("thread should be gone, got %d", codeGet)
	}
	_, modlog := e.get("/modlog")
	if !strings.Contains(modlog, "delete_post") || !strings.Contains(modlog, "mod-") || !strings.Contains(modlog, "سبام متكرر") {
		t.Fatalf("modlog missing delete entry")
	}
	// Non-staff cannot access queue.
	anon := &testEnv{t: t, srv: e.srv, ts: e.ts, st: e.st, client: &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}}
	codeQueue, qbody := anon.get("/staff/queue")
	if codeQueue == 200 && strings.Contains(qbody, "لوحة الإشراف") {
		t.Fatalf("non-staff accessed queue")
	}
	if codeQueue != http.StatusSeeOther {
		t.Fatalf("expected redirect to staff login, got %d", codeQueue)
	}
}
