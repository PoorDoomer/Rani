package web

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"hash/crc32"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

func tinyPNGWithTrailingPayload() []byte {
	var out bytes.Buffer
	out.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	chunk := func(typ string, data []byte) {
		var b [4]byte
		binary.BigEndian.PutUint32(b[:], uint32(len(data)))
		out.Write(b[:])
		out.WriteString(typ)
		out.Write(data)
		crc := crc32.NewIEEE()
		crc.Write([]byte(typ))
		crc.Write(data)
		binary.BigEndian.PutUint32(b[:], crc.Sum32())
		out.Write(b[:])
	}
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], 2)
	binary.BigEndian.PutUint32(ihdr[4:], 2)
	ihdr[8], ihdr[9] = 8, 2
	chunk("IHDR", ihdr)
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	_, _ = zw.Write([]byte{0, 255, 0, 0, 0, 255, 0, 0, 0, 255, 0, 0, 255, 0})
	_ = zw.Close()
	chunk("IDAT", z.Bytes())
	chunk("IEND", nil)
	out.WriteString("GPS-SECRET-EXIF-PAYLOAD")
	return out.Bytes()
}

func TestHomeAndSecurityHeaders(t *testing.T) {
	e := newTestEnv(t, false)
	resp, err := e.client.Get(e.ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("home status = %d", resp.StatusCode)
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" || resp.Header.Get("X-Frame-Options") != "DENY" {
		t.Fatalf("missing security headers: %v", resp.Header)
	}
	if !strings.Contains(resp.Header.Get("Content-Security-Policy"), "default-src 'self'") {
		t.Fatalf("missing CSP: %q", resp.Header.Get("Content-Security-Policy"))
	}
	if resp.Header.Get("Server") != "" {
		t.Fatalf("unexpected Server header")
	}
}

func TestAnonymousPostReplyMediaAndDelete(t *testing.T) {
	e := newTestEnv(t, false)
	_, page := e.get("/b/")
	tok := e.tokens(page)
	status, body := e.postMultipart("/b/threads", map[string]string{
		"csrf_token": tok.csrf, "name": "Zizo#secret", "subject": "موضوع تجريبي",
		"comment": ">تجربة\nمرحبا TSWIR.ORG", "captcha_token": tok.captchaToken, "captcha_answer": tok.captchaAnswer,
	}, "", "", nil)
	if status != 200 || !strings.Contains(body, "موضوع تجريبي") || !strings.Contains(body, "مرحبا TSWIR.ORG") {
		t.Fatalf("thread create failed status=%d body has subject=%v", status, strings.Contains(body, "موضوع تجريبي"))
	}
	if !strings.Contains(body, "class=\"trip\"") {
		t.Fatalf("expected tripcode in rendered thread")
	}
	// Reply with a PNG carrying a trailing EXIF-like payload.
	tok2 := e.tokens(body)
	status, body = e.postMultipart("/b/thread/1/reply", map[string]string{
		"csrf_token": tok2.csrf, "name": "", "comment": "رد تجريبي مع صورة",
		"captcha_token": tok2.captchaToken, "captcha_answer": tok2.captchaAnswer,
	}, "file", "test.png", tinyPNGWithTrailingPayload())
	if status != 200 || !strings.Contains(body, "رد تجريبي مع صورة") {
		t.Fatalf("reply failed status=%d", status)
	}
	m := regexp.MustCompile(`/media/t/([a-f0-9]{64})`).FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no media thumbnail in reply")
	}
	for _, kind := range []string{"t", "f"} {
		r, err := e.client.Get(e.ts.URL + "/media/" + kind + "/" + m[1])
		if err != nil {
			t.Fatal(err)
		}
		buf := new(bytes.Buffer)
		_, _ = buf.ReadFrom(r.Body)
		r.Body.Close()
		if r.StatusCode != 200 || buf.Len() == 0 {
			t.Fatalf("media %s status=%d len=%d", kind, r.StatusCode, buf.Len())
		}
		if bytes.Contains(buf.Bytes(), []byte("GPS-SECRET")) {
			t.Fatalf("media %s leaked trailing payload", kind)
		}
		if r.Header.Get("Content-Security-Policy") == "" {
			t.Fatalf("media missing sandbox CSP")
		}
	}
	// Self-delete reply using anonymous delete cookie + CSRF.
	df := regexp.MustCompile(`action="(/b/post/2/delete)"`).FindStringSubmatch(body)
	if df == nil {
		t.Fatalf("delete form not shown to own post")
	}
	_, after := e.postForm(df[1], map[string][]string{"csrf_token": {tok2.csrf}})
	if after != "" && strings.Contains(after, "رد تجريبي مع صورة") {
		t.Fatalf("reply still present after delete")
	}
}

func TestCSRFRejectedAndCacheTokensArePerVisitor(t *testing.T) {
	e := newTestEnv(t, false)
	status, body := e.postMultipart("/b/threads", map[string]string{"csrf_token": "bad", "comment": "x"}, "", "", nil)
	if status == 200 && strings.Contains(body, "x") && !strings.Contains(body, "انتهت") {
		t.Fatalf("bad csrf should not create thread")
	}
	threads, _, _ := e.st.ListThreadsPage(context.Background(), 1, 1, 10)
	if len(threads) != 0 {
		t.Fatalf("thread created despite bad CSRF")
	}
	// Two independent visitors get different CSRF tokens while the page body is cached.
	_, p1 := e.get("/b/")
	c2 := &http.Client{}
	resp, err := c2.Get(e.ts.URL + "/b/")
	if err != nil {
		t.Fatal(err)
	}
	buf, _ := readAll(resp)
	resp.Body.Close()
	p2 := string(buf)
	t1 := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`).FindStringSubmatch(p1)
	t2 := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`).FindStringSubmatch(p2)
	if t1 == nil || t2 == nil || t1[1] == t2[1] {
		t.Fatalf("cached page must inject per-visitor CSRF tokens")
	}
}

func readAll(resp *http.Response) ([]byte, error) {
	b := new(bytes.Buffer)
	_, err := b.ReadFrom(resp.Body)
	return b.Bytes(), err
}
