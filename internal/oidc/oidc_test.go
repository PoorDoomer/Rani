package oidc

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	testClientID     = "rani-web"
	testClientSecret = "s3cret-value"
	testRedirectURI  = "https://rani.bnadm.com/auth/member/callback"
	testAccessToken  = "fake-access-token"
	testKid          = "fake-ed25519-key"
)

// fakeProvider is a tiny loopback OIDC provider for tests: discovery, JWKS,
// token (authorization_code + PKCE) and userinfo. ID tokens are signed with a
// fresh Ed25519 key (alg EdDSA).
type fakeProvider struct {
	server *httptest.Server
	issuer string
	priv   ed25519.PrivateKey
	pub    ed25519.PublicKey

	mu sync.Mutex
	// idTokenClaims are merged into every minted ID token.
	idTokenClaims map[string]any
	// idTokenNonce is placed in the "nonce" claim unless already set there.
	idTokenNonce string
	// userInfo is returned by the userinfo endpoint.
	userInfo      map[string]any
	omitIDToken   bool
	lastCode      string
	lastVerifier  string
	lastBasicOK   bool
	tokenCalls    int
	userInfoCalls int
}

func newFakeProvider(t *testing.T) *fakeProvider {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate ed25519 key: %v", err)
	}
	f := &fakeProvider{
		priv: priv,
		pub:  pub,
		idTokenClaims: map[string]any{
			"sub": "user-123",
		},
	}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.server.Close)
	f.issuer = f.server.URL + "/api/auth"
	return f
}

func (f *fakeProvider) setIDTokenNonce(nonce string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.idTokenNonce = nonce
}

func (f *fakeProvider) setClaims(claims map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.idTokenClaims = claims
}

func (f *fakeProvider) setUserInfo(info map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.userInfo = info
}

func (f *fakeProvider) handle(w http.ResponseWriter, r *http.Request) {
	prefix := "/api/auth"
	path := strings.TrimPrefix(r.URL.Path, prefix)
	switch {
	case path == "/.well-known/openid-configuration":
		f.serveJSON(w, map[string]any{
			"issuer":                                f.issuer,
			"authorization_endpoint":                f.issuer + "/oauth2/authorize",
			"token_endpoint":                        f.issuer + "/oauth2/token",
			"jwks_uri":                              f.issuer + "/jwks",
			"userinfo_endpoint":                     f.issuer + "/oauth2/userinfo",
			"end_session_endpoint":                  f.issuer + "/oauth2/end-session",
			"response_types_supported":              []string{"code"},
			"subject_types_supported":               []string{"public"},
			"id_token_signing_alg_values_supported": []string{"EdDSA"},
			"token_endpoint_auth_methods_supported": []string{"client_secret_basic", "client_secret_post"},
			"code_challenge_methods_supported":      []string{"S256"},
		})
	case path == "/jwks":
		f.serveJSON(w, map[string]any{
			"keys": []map[string]any{{
				"kty": "OKP",
				"crv": "Ed25519",
				"x":   base64.RawURLEncoding.EncodeToString(f.pub),
				"kid": testKid,
				"use": "sig",
				"alg": "EdDSA",
			}},
		})
	case path == "/oauth2/token":
		f.handleToken(w, r)
	case path == "/oauth2/userinfo":
		f.handleUserInfo(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeProvider) handleToken(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := r.ParseForm(); err != nil {
		f.oauthError(w, "invalid_request")
		return
	}
	id, secret, ok := r.BasicAuth()
	basicOK := ok && id == testClientID && secret == testClientSecret
	if r.Form.Get("grant_type") != "authorization_code" || r.Form.Get("code") == "" || !basicOK {
		f.oauthError(w, "invalid_client")
		return
	}

	f.mu.Lock()
	f.tokenCalls++
	f.lastCode = r.Form.Get("code")
	f.lastVerifier = r.Form.Get("code_verifier")
	f.lastBasicOK = basicOK
	claims := make(map[string]any, len(f.idTokenClaims)+4)
	for k, v := range f.idTokenClaims {
		claims[k] = v
	}
	nonce := f.idTokenNonce
	omit := f.omitIDToken
	f.mu.Unlock()

	now := time.Now()
	if _, ok := claims["iss"]; !ok {
		claims["iss"] = f.issuer
	}
	if _, ok := claims["aud"]; !ok {
		claims["aud"] = testClientID
	}
	if _, ok := claims["sub"]; !ok {
		claims["sub"] = "user-123"
	}
	claims["exp"] = now.Add(time.Hour).Unix()
	claims["iat"] = now.Unix()
	if _, ok := claims["nonce"]; !ok {
		claims["nonce"] = nonce
	}
	rawIDToken, err := f.signIDToken(claims)
	if err != nil {
		http.Error(w, "signing failed", http.StatusInternalServerError)
		return
	}
	resp := map[string]any{
		"access_token": testAccessToken,
		"token_type":   "Bearer",
		"expires_in":   3600,
	}
	if !omit {
		resp["id_token"] = rawIDToken
	}
	f.serveJSON(w, resp)
}

func (f *fakeProvider) handleUserInfo(w http.ResponseWriter, r *http.Request) {
	if got := r.Header.Get("Authorization"); got != "Bearer "+testAccessToken {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	f.mu.Lock()
	f.userInfoCalls++
	info := make(map[string]any, len(f.userInfo)+1)
	for k, v := range f.userInfo {
		info[k] = v
	}
	f.mu.Unlock()
	f.serveJSON(w, info)
}

func (f *fakeProvider) signIDToken(claims map[string]any) (string, error) {
	header := map[string]any{"alg": "EdDSA", "typ": "JWT", "kid": testKid}
	h, err := json.Marshal(header)
	if err != nil {
		return "", err
	}
	p, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	signingInput := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(p)
	sig := ed25519.Sign(f.priv, []byte(signingInput))
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

func (f *fakeProvider) serveJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeProvider) oauthError(w http.ResponseWriter, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
}

func newTestClient(t *testing.T, f *fakeProvider) *Client {
	t.Helper()
	c, err := New(context.Background(), Config{
		Issuer:       f.issuer,
		ClientID:     testClientID,
		ClientSecret: testClientSecret,
		RedirectURL:  testRedirectURI,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return c
}

func TestNewValidation(t *testing.T) {
	valid := Config{
		Issuer:       "https://identity.example.com/api/auth",
		ClientID:     testClientID,
		ClientSecret: testClientSecret,
		RedirectURL:  testRedirectURI,
	}
	cases := []struct {
		name string
		mut  func(*Config)
	}{
		{"empty issuer", func(c *Config) { c.Issuer = "" }},
		{"http non-loopback issuer", func(c *Config) { c.Issuer = "http://identity.example.com/api/auth" }},
		{"ftp issuer", func(c *Config) { c.Issuer = "ftp://identity.example.com/api/auth" }},
		{"issuer with query", func(c *Config) { c.Issuer = "https://identity.example.com/api/auth?x=1" }},
		{"issuer no host", func(c *Config) { c.Issuer = "https:///api/auth" }},
		{"missing client id", func(c *Config) { c.ClientID = "  " }},
		{"missing client secret", func(c *Config) { c.ClientSecret = "" }},
		{"missing redirect", func(c *Config) { c.RedirectURL = "" }},
		{"relative redirect", func(c *Config) { c.RedirectURL = "/auth/member/callback" }},
		{"bad redirect scheme", func(c *Config) { c.RedirectURL = "javascript:alert(1)" }},
		{"invalid scope token", func(c *Config) { c.Scopes = "openid bad\"scope" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := valid
			tc.mut(&cfg)
			c, err := New(context.Background(), cfg)
			if err == nil {
				t.Fatalf("expected error, got client %+v", c)
			}
		})
	}

	// http is tolerated for loopback/localhost, so these pass issuer
	// validation and fail at discovery (connection refused, loopback only).
	for _, issuer := range []string{"http://127.0.0.1:1/api/auth", "http://localhost:1/api/auth", "http://[::1]:1/api/auth"} {
		cfg := valid
		cfg.Issuer = issuer
		_, err := New(context.Background(), cfg)
		if err == nil {
			t.Fatalf("%s: expected discovery error", issuer)
		}
		if !strings.Contains(err.Error(), "discovery failed") {
			t.Fatalf("%s: issuer rejected before discovery: %v", issuer, err)
		}
	}
}

func TestParseScopes(t *testing.T) {
	cases := []struct {
		raw  string
		want []string
	}{
		{"", []string{"openid", "profile", "email"}},
		{"profile email", []string{"openid", "profile", "email"}},
		{"openid profile", []string{"openid", "profile"}},
		{"openid openid email", []string{"openid", "email"}},
	}
	for _, tc := range cases {
		got := parseScopes(tc.raw)
		if strings.Join(got, " ") != strings.Join(tc.want, " ") {
			t.Errorf("parseScopes(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}
}

func TestBegin(t *testing.T) {
	f := newFakeProvider(t)
	c := newTestClient(t, f)

	if got := c.Issuer(); got != f.issuer {
		t.Fatalf("Issuer() = %q, want %q", got, f.issuer)
	}

	req, err := c.Begin(time.Now())
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}

	u, err := url.Parse(req.URL)
	if err != nil {
		t.Fatalf("parse auth URL: %v", err)
	}
	wantPrefix := f.issuer + "/oauth2/authorize"
	if u.Scheme+"://"+u.Host+u.Path != wantPrefix {
		t.Errorf("auth endpoint = %q, want %q", u.Scheme+"://"+u.Host+u.Path, wantPrefix)
	}
	q := u.Query()
	checks := map[string]string{
		"client_id":             testClientID,
		"redirect_uri":          testRedirectURI,
		"response_type":         "code",
		"scope":                 "openid profile email",
		"state":                 req.State,
		"nonce":                 req.Nonce,
		"code_challenge_method": "S256",
	}
	for k, want := range checks {
		if got := q.Get(k); got != want {
			t.Errorf("query %s = %q, want %q", k, got, want)
		}
	}
	if q.Has("prompt") {
		t.Errorf("Begin should not set prompt, got %q", q.Get("prompt"))
	}

	// state, nonce, verifier: 32 random bytes base64url (43 chars), all distinct.
	for name, v := range map[string]string{"state": req.State, "nonce": req.Nonce, "verifier": req.Verifier} {
		if len(v) != 43 {
			t.Errorf("%s length = %d, want 43", name, len(v))
		}
		if strings.ContainsAny(v, "+/=") {
			t.Errorf("%s is not raw base64url: %q", name, v)
		}
	}
	if req.State == req.Nonce || req.State == req.Verifier || req.Nonce == req.Verifier {
		t.Errorf("state/nonce/verifier must be distinct: %q %q %q", req.State, req.Nonce, req.Verifier)
	}

	sum := sha256.Sum256([]byte(req.Verifier))
	wantChallenge := base64.RawURLEncoding.EncodeToString(sum[:])
	if got := q.Get("code_challenge"); got != wantChallenge {
		t.Errorf("code_challenge = %q, want S256(verifier) = %q", got, wantChallenge)
	}

	req2, err := c.Begin(time.Now())
	if err != nil {
		t.Fatalf("second Begin: %v", err)
	}
	if req2.State == req.State || req2.Nonce == req.Nonce || req2.Verifier == req.Verifier {
		t.Error("Begin must generate fresh state/nonce/verifier each time")
	}
}

func TestBeginWithPrompt(t *testing.T) {
	f := newFakeProvider(t)
	c := newTestClient(t, f)
	for _, prompt := range []string{"login", "create", "consent"} {
		req, err := c.BeginWithPrompt(time.Now(), prompt)
		if err != nil {
			t.Fatalf("BeginWithPrompt(%q): %v", prompt, err)
		}
		u, err := url.Parse(req.URL)
		if err != nil {
			t.Fatalf("parse URL: %v", err)
		}
		if got := u.Query().Get("prompt"); got != prompt {
			t.Errorf("prompt = %q, want %q", got, prompt)
		}
	}
	if _, err := c.BeginWithPrompt(time.Now(), "select_account"); err == nil {
		t.Error("expected unsupported prompt to be rejected")
	}
}

func TestExchangeHappyPath(t *testing.T) {
	f := newFakeProvider(t)
	c := newTestClient(t, f)

	f.setClaims(map[string]any{
		"sub":                "user-123",
		"email":              "rani@example.com",
		"email_verified":     true,
		"name":               "Rani Tester",
		"preferred_username": "ranitester",
	})
	req, err := c.Begin(time.Now())
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	f.setIDTokenNonce(req.Nonce)

	claims, err := c.Exchange(context.Background(), "auth-code-1", req.Verifier, req.Nonce)
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	if claims.Subject != "user-123" || claims.Email != "rani@example.com" || !claims.EmailVerified ||
		claims.Name != "Rani Tester" || claims.PreferredUsername != "ranitester" || claims.Handle != "ranitester" {
		t.Errorf("unexpected claims: %+v", claims)
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	if f.lastCode != "auth-code-1" || f.lastVerifier != req.Verifier || !f.lastBasicOK {
		t.Errorf("token request code=%q verifier=%q basic=%v", f.lastCode, f.lastVerifier, f.lastBasicOK)
	}
	if f.userInfoCalls != 0 {
		t.Errorf("userinfo should not be called when name is present, calls=%d", f.userInfoCalls)
	}
}

func TestExchangeWrongNonce(t *testing.T) {
	f := newFakeProvider(t)
	c := newTestClient(t, f)
	req, err := c.Begin(time.Now())
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	f.setIDTokenNonce("some-other-nonce")

	claims, err := c.Exchange(context.Background(), "auth-code-1", req.Verifier, req.Nonce)
	if err == nil {
		t.Fatalf("expected nonce mismatch error, got claims %+v", claims)
	}
	if !strings.Contains(err.Error(), "nonce") {
		t.Errorf("error = %v, want mention of nonce", err)
	}
}

func TestExchangeMissingIDToken(t *testing.T) {
	f := newFakeProvider(t)
	c := newTestClient(t, f)
	req, err := c.Begin(time.Now())
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	f.mu.Lock()
	f.omitIDToken = true
	f.mu.Unlock()

	if _, err := c.Exchange(context.Background(), "auth-code-1", req.Verifier, req.Nonce); err == nil {
		t.Fatal("expected error when id_token is absent")
	}
}

func TestExchangeUserInfoMergeAndHandleFallback(t *testing.T) {
	sub := "user-abc"
	sum := sha256.Sum256([]byte(sub))
	wantFallback := "membre-" + hex.EncodeToString(sum[:])[:8]

	cases := []struct {
		name       string
		userInfo   map[string]any
		wantName   string
		wantEmail  string
		wantHandle string
		wantCalls  int
	}{
		{
			name:       "userinfo supplies name and preferred_username",
			userInfo:   map[string]any{"name": "Fallback Name", "preferred_username": "fbuser", "email": "fb@example.com", "email_verified": "true"},
			wantName:   "Fallback Name",
			wantEmail:  "fb@example.com",
			wantHandle: "fbuser",
			wantCalls:  1,
		},
		{
			name:       "userinfo supplies only name",
			userInfo:   map[string]any{"name": "Only Name"},
			wantName:   "Only Name",
			wantHandle: "Only Name",
			wantCalls:  1,
		},
		{
			name:       "no profile info falls back to hash of subject",
			userInfo:   map[string]any{},
			wantHandle: wantFallback,
			wantCalls:  1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeProvider(t)
			c := newTestClient(t, f)
			f.setClaims(map[string]any{"sub": sub})
			f.setUserInfo(tc.userInfo)
			req, err := c.Begin(time.Now())
			if err != nil {
				t.Fatalf("Begin: %v", err)
			}
			f.setIDTokenNonce(req.Nonce)

			claims, err := c.Exchange(context.Background(), "code", req.Verifier, req.Nonce)
			if err != nil {
				t.Fatalf("Exchange: %v", err)
			}
			if claims.Subject != sub || claims.Name != tc.wantName || claims.Email != tc.wantEmail || claims.Handle != tc.wantHandle {
				t.Errorf("claims = %+v, want name=%q email=%q handle=%q", claims, tc.wantName, tc.wantEmail, tc.wantHandle)
			}
			if strings.Contains(tc.wantEmail, "@") && !claims.EmailVerified {
				t.Errorf("email_verified string claim should parse as true: %+v", claims)
			}
			f.mu.Lock()
			calls := f.userInfoCalls
			f.mu.Unlock()
			if calls != tc.wantCalls {
				t.Errorf("userinfo calls = %d, want %d", calls, tc.wantCalls)
			}
		})
	}
}

func TestExchangeRejectsBadArgs(t *testing.T) {
	f := newFakeProvider(t)
	c := newTestClient(t, f)
	ctx := context.Background()
	if _, err := c.Exchange(ctx, "", "v", "n"); err == nil {
		t.Error("expected error for empty code")
	}
	if _, err := c.Exchange(ctx, "code", "", "n"); err == nil {
		t.Error("expected error for empty verifier")
	}
	if _, err := c.Exchange(ctx, "code", "v", ""); err == nil {
		t.Error("expected error for empty nonce")
	}
}

func TestEndSessionURL(t *testing.T) {
	f := newFakeProvider(t)
	c := newTestClient(t, f)

	raw := c.EndSessionURL("id.token.value", "https://rani.bnadm.com/")
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse end session URL: %v", err)
	}
	if got, want := u.Scheme+"://"+u.Host+u.Path, f.issuer+"/oauth2/end-session"; got != want {
		t.Errorf("end session endpoint = %q, want %q", got, want)
	}
	q := u.Query()
	if q.Get("id_token_hint") != "id.token.value" {
		t.Errorf("id_token_hint = %q", q.Get("id_token_hint"))
	}
	if q.Get("post_logout_redirect_uri") != "https://rani.bnadm.com/" {
		t.Errorf("post_logout_redirect_uri = %q", q.Get("post_logout_redirect_uri"))
	}
	if q.Get("client_id") != testClientID {
		t.Errorf("client_id = %q", q.Get("client_id"))
	}

	// Without an advertised end_session_endpoint, logout is a no-op.
	if got := (&Client{}).EndSessionURL("id", "https://rani.bnadm.com/"); got != "" {
		t.Errorf("unsupported provider should return empty URL, got %q", got)
	}
}
