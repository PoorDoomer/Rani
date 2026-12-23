// Package oidc is an optional OpenID Connect client for the external
// identity-desu service. Posting on Rani never requires it: members may link
// an external identity, but anonymous posting remains the default.
package oidc

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

const (
	defaultScopes  = "openid profile email"
	fallbackPrefix = "membre-"
)

// Config holds the OIDC client settings, normally read from RANI_OIDC_* env
// vars by the caller.
type Config struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	RedirectURL  string
	Scopes       string
}

// Client is a configured OIDC relying party bound to a discovered provider.
type Client struct {
	issuer        string
	provider      *oidc.Provider
	oauth         *oauth2.Config
	verifier      *oidc.IDTokenVerifier
	endSessionURL string
}

// AuthRequest is the result of starting a login: the provider URL to redirect
// the browser to, plus the secrets the caller must keep server-side (in a
// short-lived cookie or session) until the callback arrives.
type AuthRequest struct {
	URL      string
	State    string
	Nonce    string
	Verifier string
}

// Claims are the identity facts Rani needs from a verified ID token.
type Claims struct {
	Subject           string
	Email             string
	Name              string
	PreferredUsername string
	Handle            string
	EmailVerified     bool
}

// New validates cfg, performs OIDC discovery against the issuer, and builds
// the oauth2 and token-verification pieces. It only contacts the issuer (no
// network activity happens at package init).
func New(ctx context.Context, cfg Config) (*Client, error) {
	issuer := strings.TrimRight(strings.TrimSpace(cfg.Issuer), "/")
	if err := validateIssuer(issuer); err != nil {
		return nil, err
	}
	clientID := strings.TrimSpace(cfg.ClientID)
	if clientID == "" {
		return nil, errors.New("oidc: client id is required")
	}
	if cfg.ClientSecret == "" {
		return nil, errors.New("oidc: client secret is required")
	}
	redirect := strings.TrimSpace(cfg.RedirectURL)
	if redirect == "" {
		return nil, errors.New("oidc: redirect url is required")
	}
	if err := validateRedirectURL(redirect); err != nil {
		return nil, err
	}

	scopes := parseScopes(cfg.Scopes)
	if scopes == nil {
		return nil, errors.New("oidc: scopes are invalid")
	}

	provider, err := oidc.NewProvider(ctx, issuer)
	if err != nil {
		return nil, fmt.Errorf("oidc: discovery failed: %w", err)
	}
	endpoint := provider.Endpoint()
	if endpoint.AuthURL == "" || endpoint.TokenURL == "" {
		return nil, errors.New("oidc: discovery returned incomplete endpoints")
	}
	// identity-desu supports client_secret_basic; make the token request use
	// HTTP Basic auth rather than relying on style auto-detection.
	endpoint.AuthStyle = oauth2.AuthStyleInHeader

	var meta struct {
		EndSessionEndpoint string `json:"end_session_endpoint"`
	}
	_ = provider.Claims(&meta)

	return &Client{
		issuer:   issuer,
		provider: provider,
		oauth: &oauth2.Config{
			ClientID:     clientID,
			ClientSecret: cfg.ClientSecret,
			Endpoint:     endpoint,
			RedirectURL:  redirect,
			Scopes:       scopes,
		},
		verifier:      provider.Verifier(&oidc.Config{ClientID: clientID}),
		endSessionURL: meta.EndSessionEndpoint,
	}, nil
}

func validateIssuer(issuer string) error {
	if issuer == "" {
		return errors.New("oidc: issuer is required")
	}
	u, err := url.Parse(issuer)
	if err != nil {
		return fmt.Errorf("oidc: invalid issuer: %w", err)
	}
	if u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("oidc: issuer must be an absolute URL without query or fragment")
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return nil
	case "http":
		if isLoopbackHost(u.Hostname()) {
			return nil
		}
		return errors.New("oidc: http issuer is only allowed for loopback/localhost")
	default:
		return errors.New("oidc: issuer must use https")
	}
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func validateRedirectURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("oidc: invalid redirect url: %w", err)
	}
	if u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return errors.New("oidc: redirect url must be an absolute http(s) URL")
	}
	return nil
}

// parseScopes splits a space-separated scope list, defaults it when empty,
// and guarantees "openid" is present. It returns nil if the input contains an
// invalid scope token (quotes, backslashes, or control characters).
func parseScopes(raw string) []string {
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		fields = strings.Fields(defaultScopes)
	}
	seen := make(map[string]bool, len(fields)+1)
	out := make([]string, 0, len(fields)+1)
	hasOpenID := false
	for _, s := range fields {
		if !validScopeToken(s) {
			return nil
		}
		if seen[s] {
			continue
		}
		seen[s] = true
		if s == "openid" {
			hasOpenID = true
		}
		out = append(out, s)
	}
	if !hasOpenID {
		out = append([]string{"openid"}, out...)
	}
	return out
}

func validScopeToken(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		// RFC 6749 §3.3: %x21 / %x23-5B / %x5D-7E
		if r < 0x21 || r > 0x7e || r == '"' || r == '\\' {
			return false
		}
	}
	return true
}

// Begin starts an authorization-code + PKCE (S256) login with no prompt
// override.
func (c *Client) Begin(now time.Time) (*AuthRequest, error) {
	return c.BeginWithPrompt(now, "")
}

// BeginWithPrompt is Begin with an optional OIDC "prompt" value: "" (provider
// default), "login", "create", or "consent". The now argument lets callers
// share a clock; state/nonce expiry is tracked by the caller alongside these
// values.
func (c *Client) BeginWithPrompt(now time.Time, prompt string) (*AuthRequest, error) {
	_ = now
	switch prompt {
	case "", "login", "create", "consent":
	default:
		return nil, fmt.Errorf("oidc: unsupported prompt %q", prompt)
	}

	state, err := randomToken()
	if err != nil {
		return nil, fmt.Errorf("oidc: generate state: %w", err)
	}
	nonce, err := randomToken()
	if err != nil {
		return nil, fmt.Errorf("oidc: generate nonce: %w", err)
	}
	verifier, err := randomToken()
	if err != nil {
		return nil, fmt.Errorf("oidc: generate pkce verifier: %w", err)
	}

	opts := []oauth2.AuthCodeOption{
		oauth2.S256ChallengeOption(verifier),
		oidc.Nonce(nonce),
	}
	if prompt != "" {
		opts = append(opts, oauth2.SetAuthURLParam("prompt", prompt))
	}

	return &AuthRequest{
		URL:      c.oauth.AuthCodeURL(state, opts...),
		State:    state,
		Nonce:    nonce,
		Verifier: verifier,
	}, nil
}

// randomToken returns 32 cryptographically random bytes as base64url (no
// padding). Used for state, nonce, and the PKCE code verifier (43 chars).
func randomToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// rawClaims mirrors the ID token / userinfo claim names we consume.
type rawClaims struct {
	Subject           string          `json:"sub"`
	Email             string          `json:"email"`
	EmailVerified     json.RawMessage `json:"email_verified"`
	Name              string          `json:"name"`
	PreferredUsername string          `json:"preferred_username"`
}

// Exchange redeems an authorization code (with its PKCE verifier), verifies
// the returned ID token signature/issuer/audience/expiry, checks the nonce
// bound to this login, and maps claims into a Claims value. If the ID token
// has no "name", userinfo is fetched and merged (best effort).
func (c *Client) Exchange(ctx context.Context, code, verifier, nonce string) (*Claims, error) {
	if strings.TrimSpace(code) == "" {
		return nil, errors.New("oidc: authorization code is required")
	}
	if verifier == "" {
		return nil, errors.New("oidc: pkce verifier is required")
	}
	if nonce == "" {
		return nil, errors.New("oidc: nonce is required")
	}

	token, err := c.oauth.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return nil, fmt.Errorf("oidc: token exchange failed: %w", err)
	}

	rawIDToken, ok := token.Extra("id_token").(string)
	if !ok || rawIDToken == "" {
		return nil, errors.New("oidc: token response has no id_token")
	}

	idToken, err := c.verifier.Verify(ctx, rawIDToken)
	if err != nil {
		return nil, fmt.Errorf("oidc: id_token verification failed: %w", err)
	}
	if subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(nonce)) != 1 {
		return nil, errors.New("oidc: id_token nonce mismatch")
	}

	var raw rawClaims
	if err := idToken.Claims(&raw); err != nil {
		return nil, fmt.Errorf("oidc: decode id_token claims: %w", err)
	}
	subject := strings.TrimSpace(raw.Subject)
	if subject == "" {
		return nil, errors.New("oidc: id_token has no subject")
	}

	claims := &Claims{
		Subject:           subject,
		Email:             raw.Email,
		Name:              raw.Name,
		PreferredUsername: raw.PreferredUsername,
		EmailVerified:     parseBoolClaim(raw.EmailVerified),
	}

	// identity-desu may omit the profile name from the ID token; fill gaps
	// from userinfo when name is missing.
	if strings.TrimSpace(claims.Name) == "" && c.provider.UserInfoEndpoint() != "" {
		if ui, err := c.provider.UserInfo(ctx, oauth2.StaticTokenSource(token)); err == nil {
			okSub := ui.Subject == "" || ui.Subject == subject
			if okSub {
				var extra rawClaims
				if ui.Claims(&extra) == nil {
					if claims.Email == "" {
						claims.Email = extra.Email
					}
					if !claims.EmailVerified {
						claims.EmailVerified = parseBoolClaim(extra.EmailVerified) || ui.EmailVerified
					}
					if strings.TrimSpace(claims.Name) == "" {
						claims.Name = extra.Name
					}
					if strings.TrimSpace(claims.PreferredUsername) == "" {
						claims.PreferredUsername = extra.PreferredUsername
					}
				}
			}
		}
	}

	claims.Handle = handleFor(claims)
	return claims, nil
}

// parseBoolClaim tolerates email_verified encoded as a JSON bool or string.
func parseBoolClaim(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err == nil {
		return b
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return strings.EqualFold(strings.TrimSpace(s), "true")
	}
	return false
}

// handleFor picks the public member handle: preferred_username, else name,
// else a stable opaque "membre-<hash8>" derived from the subject.
func handleFor(c *Claims) string {
	if h := strings.TrimSpace(c.PreferredUsername); h != "" {
		return h
	}
	if n := strings.TrimSpace(c.Name); n != "" {
		return n
	}
	sum := sha256.Sum256([]byte(c.Subject))
	return fallbackPrefix + hex.EncodeToString(sum[:])[:8]
}

// EndSessionURL builds the provider's RP-initiated logout URL when discovery
// advertised an end_session_endpoint. It is best effort: an empty string is
// returned when the provider does not support logout, in which case callers
// simply clear their local session.
func (c *Client) EndSessionURL(idToken, postLogoutRedirect string) string {
	if c.endSessionURL == "" {
		return ""
	}
	u, err := url.Parse(c.endSessionURL)
	if err != nil {
		return ""
	}
	q := u.Query()
	if idToken != "" {
		q.Set("id_token_hint", idToken)
	}
	if postLogoutRedirect != "" {
		q.Set("post_logout_redirect_uri", postLogoutRedirect)
	}
	q.Set("client_id", c.oauth.ClientID)
	u.RawQuery = q.Encode()
	return u.String()
}

// Issuer returns the issuer this client was configured with.
func (c *Client) Issuer() string {
	return c.issuer
}
