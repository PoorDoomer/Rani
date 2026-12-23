package web

import (
	"bytes"
	"context"
	"encoding/json"
	"html"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/PoorDoomer/Rani/internal/config"
	"github.com/PoorDoomer/Rani/internal/domain"
	"github.com/PoorDoomer/Rani/internal/store"
)

type testEnv struct {
	t      *testing.T
	srv    *Server
	ts     *httptest.Server
	client *http.Client
	st     *store.MemoryStore
}

func newTestEnv(t *testing.T, withStaff bool) *testEnv {
	t.Helper()
	cfg := &config.Config{
		Env: "development", BaseURL: "http://example.test", Driver: "memory", DataDir: t.TempDir(),
		StaticDir: "../../web/static", TemplatesDir: "../../web/templates",
		MediaSecret: "media-test", IPSecret: "ip-test", SessionSecret: "sess-test", CSRFSecret: "csrf-test",
		TripcodeSecret: "trip-test", DeleteSecret: "del-test", PoWSecret: "pow-test", CaptchaSecret: "cap-test",
		StaffSecret: "staff-test", PassIssueSecret: "pass-test", BoardDailyKey: "board-test", MediaMaxBytes: 8 << 20,
	}
	st := store.NewMemory()
	ctx := context.Background()
	boards := []domain.Board{
		{Slug: "b", TitleAr: "عشوائي", DefaultAnon: "Charmol", BumpLimit: 300, MaxActiveThreads: 150, ImageRequiredOP: false},
		{Slug: "dahk", TitleAr: "ضحك", DefaultAnon: "Charmol", BumpLimit: 300, MaxActiveThreads: 150, ImageRequiredOP: true},
	}
	for i := range boards {
		bb := boards[i]
		if err := st.CreateBoard(ctx, &bb); err != nil {
			t.Fatalf("create board: %v", err)
		}
	}
	srv, err := New(ctx, cfg, st)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	jar, _ := cookiejar.New(nil)
	cl := &http.Client{Jar: jar, CheckRedirect: func(req *http.Request, via []*http.Request) error { return nil }}
	return &testEnv{t: t, srv: srv, ts: ts, client: cl, st: st}
}

func (e *testEnv) get(path string) (int, string) {
	e.t.Helper()
	resp, err := e.client.Get(e.ts.URL + path)
	if err != nil {
		e.t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

type formTokens struct {
	csrf, captchaToken, captchaAnswer string
}

func (e *testEnv) tokens(page string) formTokens {
	e.t.Helper()
	csrf := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`).FindStringSubmatch(page)
	cap := regexp.MustCompile(`name="captcha_token" value="([^"]+)"`).FindStringSubmatch(page)
	sum := regexp.MustCompile(`(\d+) \+ (\d+)`).FindStringSubmatch(html.UnescapeString(page))
	if csrf == nil || cap == nil || sum == nil {
		e.t.Fatalf("tokens not found in page (csrf=%v cap=%v sum=%v)", csrf != nil, cap != nil, sum != nil)
	}
	a, b := 0, 0
	for _, c := range sum[1] {
		a = a*10 + int(c-'0')
	}
	for _, c := range sum[2] {
		b = b*10 + int(c-'0')
	}
	return formTokens{csrf: csrf[1], captchaToken: cap[1], captchaAnswer: itoa(a + b)}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func (e *testEnv) postMultipart(path string, fields map[string]string, fileField, filename string, fileBytes []byte) (int, string) {
	e.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		_ = mw.WriteField(k, v)
	}
	if fileField != "" {
		fw, _ := mw.CreateFormFile(fileField, filename)
		_, _ = fw.Write(fileBytes)
	}
	_ = mw.Close()
	req, _ := http.NewRequest(http.MethodPost, e.ts.URL+path, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Origin", e.ts.URL)
	resp, err := e.client.Do(req)
	if err != nil {
		e.t.Fatalf("POST %s: %v", path, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func (e *testEnv) postForm(path string, values url.Values) (int, string) {
	e.t.Helper()
	req, _ := http.NewRequest(http.MethodPost, e.ts.URL+path, strings.NewReader(values.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", e.ts.URL)
	resp, err := e.client.Do(req)
	if err != nil {
		e.t.Fatalf("POST %s: %v", path, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}
