package staffauth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const sessionNonceBytes = 16

var (
	// ErrInvalidSecret is returned when a session manager has an empty secret.
	ErrInvalidSecret = errors.New("staffauth: session secret must not be empty")
	// ErrInvalidTTL is returned when a session manager has a non-positive TTL.
	ErrInvalidTTL = errors.New("staffauth: session TTL must be positive")
	// ErrEmptyUsername is returned when a session is issued without a username.
	ErrEmptyUsername = errors.New("staffauth: username must not be empty")
	// ErrSessionInvalid is returned when a session token is malformed or its
	// MAC does not verify.
	ErrSessionInvalid = errors.New("staffauth: invalid session token")
	// ErrSessionExpired is returned when a session token's Exp is at or before
	// the verification time.
	ErrSessionExpired = errors.New("staffauth: session expired")
)

// Session is the payload carried by a session token.
type Session struct {
	Username string    `json:"username"`
	Role     string    `json:"role"`
	Exp      time.Time `json:"exp"`
	Nonce    string    `json:"nonce"`
}

// SessionManager issues and verifies HMAC-SHA256 signed session tokens. The
// token format is base64url(JSON payload) + "." + base64url(HMAC-SHA256).
type SessionManager struct {
	Secret []byte
	TTL    time.Duration
}

// NewSessionManager returns a manager using a copy of secret and the given TTL.
func NewSessionManager(secret []byte, ttl time.Duration) *SessionManager {
	cp := make([]byte, len(secret))
	copy(cp, secret)
	return &SessionManager{Secret: cp, TTL: ttl}
}

// Issue creates a signed session token for username and role, expiring at
// now+TTL. A zero now uses the current time.
func (m *SessionManager) Issue(username, role string, now time.Time) (token string, err error) {
	if m == nil || len(m.Secret) == 0 {
		return "", ErrInvalidSecret
	}
	if m.TTL <= 0 {
		return "", ErrInvalidTTL
	}
	if username == "" {
		return "", ErrEmptyUsername
	}
	if now.IsZero() {
		now = time.Now()
	}

	nonce := make([]byte, sessionNonceBytes)
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("staffauth: generate session nonce: %w", err)
	}

	payload := Session{
		Username: username,
		Role:     role,
		Exp:      now.Add(m.TTL).UTC(),
		Nonce:    base64.RawURLEncoding.EncodeToString(nonce),
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("staffauth: marshal session: %w", err)
	}

	payloadSeg := base64.RawURLEncoding.EncodeToString(raw)
	macSeg := base64.RawURLEncoding.EncodeToString(sessionMAC(m.Secret, payloadSeg))
	return payloadSeg + "." + macSeg, nil
}

// Verify checks the token's MAC and expiry. A zero now uses the current time.
// Expired sessions yield ErrSessionExpired; malformed or tampered tokens yield
// ErrSessionInvalid.
func (m *SessionManager) Verify(token string, now time.Time) (Session, error) {
	var zero Session
	if m == nil || len(m.Secret) == 0 {
		return zero, ErrInvalidSecret
	}

	parts := strings.Split(token, ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return zero, fmt.Errorf("%w: malformed token", ErrSessionInvalid)
	}

	gotMAC, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return zero, fmt.Errorf("%w: invalid signature encoding", ErrSessionInvalid)
	}
	expectedMAC := sessionMAC(m.Secret, parts[0])
	if !hmac.Equal(gotMAC, expectedMAC) {
		return zero, fmt.Errorf("%w: signature mismatch", ErrSessionInvalid)
	}

	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return zero, fmt.Errorf("%w: invalid payload encoding", ErrSessionInvalid)
	}
	var sess Session
	if err := json.Unmarshal(raw, &sess); err != nil {
		return zero, fmt.Errorf("%w: invalid payload", ErrSessionInvalid)
	}
	if sess.Username == "" || sess.Exp.IsZero() {
		return zero, fmt.Errorf("%w: missing required fields", ErrSessionInvalid)
	}

	if now.IsZero() {
		now = time.Now()
	}
	if !now.Before(sess.Exp) {
		return zero, ErrSessionExpired
	}
	return sess, nil
}

func sessionMAC(secret []byte, payloadSeg string) []byte {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(payloadSeg))
	return mac.Sum(nil)
}
