package web

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"
)

func hmacHex(secret []byte, parts ...string) string {
	m := hmac.New(sha256.New, secret)
	for i, p := range parts {
		if i > 0 {
			m.Write([]byte("|"))
		}
		m.Write([]byte(p))
	}
	return fmt.Sprintf("%x", m.Sum(nil))
}

func (s *Server) cookie(r *http.Request, name string) string {
	c, err := r.Cookie(name)
	if err != nil {
		return ""
	}
	return c.Value
}

func (s *Server) setCookie(w http.ResponseWriter, name, value string, maxAge int, httpOnly bool) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: value, Path: "/", MaxAge: maxAge, HttpOnly: httpOnly,
		Secure: s.cfg.IsProd(), SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) csrfFor(w http.ResponseWriter, r *http.Request) string {
	id := s.cookie(r, "rani_csrf")
	if id == "" || len(id) < 16 {
		id = randomHex(16)
		s.setCookie(w, "rani_csrf", id, 30*24*3600, true)
	}
	return hmacHex(s.csrfSecret, "csrf", id)
}

func (s *Server) verifyCSRF(r *http.Request, token string) bool {
	id := s.cookie(r, "rani_csrf")
	if id == "" || token == "" {
		return false
	}
	expected := hmacHex(s.csrfSecret, "csrf", id)
	return subtle.ConstantTimeCompare([]byte(expected), []byte(token)) == 1
}

// clientIP is only ever used transiently to compute blind HMAC tokens.
func (s *Server) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	host = strings.TrimSpace(host)
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			first := strings.TrimSpace(strings.Split(xff, ",")[0])
			if net.ParseIP(first) != nil {
				host = first
			}
		}
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.String()
	}
	return host
}

func subnetOf(ipStr string) string {
	ip := net.ParseIP(ipStr)
	if ip == nil {
		return "unknown"
	}
	if v4 := ip.To4(); v4 != nil {
		return ipStr + "/24"
	}
	return ipStr + "/48"
}

// blindToken returns HMAC(secret, raw IP) and immediately discards the raw IP.
func (s *Server) blindToken(r *http.Request) string {
	return hmacHex(s.ipSecret, "ip", s.clientIP(r))
}

func (s *Server) subnetToken(r *http.Request) string {
	return hmacHex(s.ipSecret, "subnet", subnetOf(s.clientIP(r)))
}

type memberPayload struct {
	ID     int64  `json:"id"`
	Handle string `json:"h"`
	Name   string `json:"n,omitempty"`
	Exp    int64  `json:"exp"`
}

func (s *Server) setMemberCookie(w http.ResponseWriter, m *memberPayload) {
	raw, _ := json.Marshal(m)
	p := base64.RawURLEncoding.EncodeToString(raw)
	sig := hmacHex(s.sessionKey, "member", p)
	s.setCookie(w, "rani_member", p+"."+sig, 7*24*3600, true)
}

func (s *Server) currentMember(r *http.Request) *MemberView {
	val := s.cookie(r, "rani_member")
	if val == "" {
		return nil
	}
	parts := strings.Split(val, ".")
	if len(parts) != 2 {
		return nil
	}
	sig := hmacHex(s.sessionKey, "member", parts[0])
	if subtle.ConstantTimeCompare([]byte(sig), []byte(parts[1])) != 1 {
		return nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil
	}
	var p memberPayload
	if err := json.Unmarshal(raw, &p); err != nil || time.Now().Unix() > p.Exp {
		return nil
	}
	name := p.Name
	if name == "" {
		name = p.Handle
	}
	return &MemberView{Handle: p.Handle, DisplayName: name}
}

type staffSessionInfo struct {
	Username string
	Role     string
}

func (s *Server) currentStaff(r *http.Request) *staffSessionInfo {
	tok := s.cookie(r, "rani_staff")
	if tok == "" {
		return nil
	}
	sess, err := s.staffSess.Verify(tok, time.Now())
	if err != nil {
		return nil
	}
	return &staffSessionInfo{Username: sess.Username, Role: sess.Role}
}

func (s *Server) setFlash(w http.ResponseWriter, msg string) {
	s.setCookie(w, "rani_flash", base64.RawURLEncoding.EncodeToString([]byte(msg)), 120, true)
}

func (s *Server) takeFlash(w http.ResponseWriter, r *http.Request) string {
	v := s.cookie(r, "rani_flash")
	if v == "" {
		return ""
	}
	s.setCookie(w, "rani_flash", "", -1, true)
	b, err := base64.RawURLEncoding.DecodeString(v)
	if err != nil {
		return ""
	}
	return string(b)
}
