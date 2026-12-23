package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

func TestCachedBoardServesFreshTokens(t *testing.T) {
	e := newTestEnv(t, false)
	resp1, err := e.client.Get(e.ts.URL + "/b/")
	if err != nil {
		t.Fatal(err)
	}
	b1 := new(strings.Builder)
	_, _ = copyTo(b1, resp1)
	resp1.Body.Close()
	resp2, err := e.client.Get(e.ts.URL + "/b/")
	if err != nil {
		t.Fatal(err)
	}
	b2 := new(strings.Builder)
	_, _ = copyTo(b2, resp2)
	resp2.Body.Close()
	if strings.Contains(resp1.Header.Get("Cache-Control"), "max-age=3") {
		t.Fatalf("board page with form tokens must not be publicly cached: %q", resp1.Header.Get("Cache-Control"))
	}
	tok := regexp.MustCompile(`name="pow_challenge" value="([^"]+)"`)
	m1, m2 := tok.FindStringSubmatch(b1.String()), tok.FindStringSubmatch(b2.String())
	if m1 == nil || m2 == nil || m1[1] == m2[1] || m1[1] == PowChallengePlaceholder || strings.Contains(b1.String(), "PLACEHOLDER") {
		t.Fatalf("cached board page must inject fresh PoW tokens (m1=%v m2=%v)", m1, m2)
	}
}

func TestFormPreservedOnValidationError(t *testing.T) {
	e := newTestEnv(t, false)
	_, page := e.get("/b/")
	tok := e.tokens(page)
	status, body := e.postMultipart("/b/threads", map[string]string{
		"csrf_token": tok.csrf, "subject": "SUBJECT_KEEP", "comment": "COMMENT_KEEP",
	}, "", "", nil)
	if status != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 with preserved form, got %d", status)
	}
	if !strings.Contains(body, "SUBJECT_KEEP") || !strings.Contains(body, "COMMENT_KEEP") {
		t.Fatalf("form values were not preserved on validation error")
	}
}

func TestRenderedHTMLNotEscapedAndLivePostsAPI(t *testing.T) {
	e := newTestEnv(t, false)
	_, page := e.get("/b/")
	tok := e.tokens(page)
	status, body := e.postMultipart("/b/threads", map[string]string{
		"csrf_token": tok.csrf, "subject": "HTMLCHECK", "comment": ">greentext line\nplain >>1",
		"captcha_token": tok.captchaToken, "captcha_answer": tok.captchaAnswer,
	}, "", "", nil)
	if status != 200 {
		t.Fatalf("thread create status=%d", status)
	}
	if strings.Contains(body, "&lt;span") || strings.Contains(body, "&lt;br&gt;") {
		t.Fatalf("post HTML is double-escaped")
	}
	if !strings.Contains(body, `<span class="greentext">&gt;greentext line</span>`) {
		t.Fatalf("greentext span missing or escaped")
	}
	// Reply then fetch live fragment API.
	tok2 := e.tokens(body)
	_, body = e.postMultipart("/b/thread/1/reply", map[string]string{
		"csrf_token": tok2.csrf, "comment": "LIVE_REPLY_XYZ",
		"captcha_token": tok2.captchaToken, "captcha_answer": tok2.captchaAnswer,
	}, "", "", nil)
	resp, err := e.client.Get(e.ts.URL + "/api/v1/boards/b/threads/1/posts?after=1")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		ReplyCount int    `json:"reply_count"`
		HTML       string `json:"html"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out.ReplyCount != 1 || !strings.Contains(out.HTML, "LIVE_REPLY_XYZ") || !strings.Contains(out.HTML, `id="p2"`) {
		t.Fatalf("live posts API wrong: count=%d htmlHas=%v", out.ReplyCount, strings.Contains(out.HTML, "LIVE_REPLY_XYZ"))
	}
}

func TestStaffQueueShowsReportPreview(t *testing.T) {
	e := newTestEnv(t, true)
	_, page := e.get("/b/")
	tok := e.tokens(page)
	_, body := e.postMultipart("/b/threads", map[string]string{
		"csrf_token": tok.csrf, "subject": "REPORTME", "comment": "REPORTED_BODY_TEXT",
		"captcha_token": tok.captchaToken, "captcha_answer": tok.captchaAnswer,
	}, "", "", nil)
	tok2 := e.tokens(body)
	_, _ = e.postForm("/b/post/1/report", url.Values{
		"csrf_token": {tok2.csrf}, "category": {"spam"}, "reason": {"REASON_TEXT"},
	})
	// Insert staff + login directly via helper flow.
	u := staffFixture(t, e)
	_, loginPage := e.get("/staff/login")
	csrfM := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`).FindStringSubmatch(loginPage)
	_, queue := e.postForm("/staff/login", url.Values{
		"csrf_token": {csrfM[1]}, "username": {u.username}, "password": {u.password}, "totp": {u.totpCode()},
	})
	if !strings.Contains(queue, "REPORTED_BODY_TEXT") || !strings.Contains(queue, "REASON_TEXT") {
		t.Fatalf("staff queue does not show reported post preview")
	}
	_ = context.Background()
}
