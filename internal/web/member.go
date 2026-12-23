package web

import (
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"time"

	"github.com/PoorDoomer/Rani/internal/domain"
)

type oidcTxn struct {
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"`
	Exp      int64  `json:"e"`
}

func (s *Server) handleMemberLogin(w http.ResponseWriter, r *http.Request) {
	if s.oidc == nil {
		s.redirectFlash(w, r, "/", "تسجيل الدخول عبر identity-desu غير مفعل. تقدر تصيفط بلا حساب بحال Charmol.")
		return
	}
	prompt := r.URL.Query().Get("prompt")
	switch prompt {
	case "login", "create", "consent":
	default:
		prompt = ""
	}
	req, err := s.oidc.BeginWithPrompt(time.Now(), prompt)
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, "ما قدرناش نبداو تسجيل الدخول")
		return
	}
	raw, _ := json.Marshal(oidcTxn{State: req.State, Nonce: req.Nonce, Verifier: req.Verifier, Exp: time.Now().Add(10 * time.Minute).Unix()})
	s.setCookie(w, "rani_oidc", base64.RawURLEncoding.EncodeToString(raw), 600, true)
	http.Redirect(w, r, req.URL, http.StatusFound)
}

func (s *Server) handleMemberCallback(w http.ResponseWriter, r *http.Request) {
	if s.oidc == nil {
		s.renderError(w, r, http.StatusServiceUnavailable, "تسجيل الدخول غير مفعل")
		return
	}
	code := r.URL.Query().Get("code")
	state := r.URL.Query().Get("state")
	if code == "" || state == "" || r.URL.Query().Get("error") != "" {
		s.redirectFlash(w, r, "/", "تسجيل الدخول ما تمش ولا تلغى.")
		return
	}
	rawTxn := s.cookie(r, "rani_oidc")
	s.setCookie(w, "rani_oidc", "", -1, true)
	decoded, err := base64.RawURLEncoding.DecodeString(rawTxn)
	if err != nil {
		s.redirectFlash(w, r, "/", "جلسة تسجيل الدخول ماشي صالحة.")
		return
	}
	var txn oidcTxn
	if err := json.Unmarshal(decoded, &txn); err != nil || txn.Exp < time.Now().Unix() {
		s.redirectFlash(w, r, "/", "جلسة تسجيل الدخول انتهت.")
		return
	}
	if subtle.ConstantTimeCompare([]byte(txn.State), []byte(state)) != 1 {
		s.redirectFlash(w, r, "/", "حالة تسجيل الدخول ماشي مطابقة.")
		return
	}
	claims, err := s.oidc.Exchange(r.Context(), code, txn.Verifier, txn.Nonce)
	if err != nil {
		s.redirectFlash(w, r, "/", "ما قدرناش نتحققو من الحساب ديالك.")
		return
	}
	handle := claims.Handle
	if handle == "" {
		handle = "membre"
	}
	display := claims.Name
	if display == "" {
		display = handle
	}
	m, err := s.store.GetMemberBySubject(r.Context(), claims.Subject)
	if err != nil || m == nil {
		m = &domain.Member{Subject: claims.Subject, Handle: handle, DisplayName: display}
	} else {
		m.Handle, m.DisplayName = handle, display
	}
	if err := s.store.UpsertMember(r.Context(), m); err != nil {
		s.redirectFlash(w, r, "/", "ما قدرناش نحفظو الحساب.")
		return
	}
	s.setMemberCookie(w, &memberPayload{ID: m.ID, Handle: m.Handle, Name: m.DisplayName, Exp: time.Now().Add(7 * 24 * time.Hour).Unix()})
	s.cache.Clear()
	s.redirectFlash(w, r, "/", "مرحبا "+m.DisplayName+"! تبقى تصيفط بحال Charmol إلا بغيتي.")
}

func (s *Server) handleMemberLogout(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	if s.verifyCSRF(r, r.FormValue("csrf_token")) {
		s.setCookie(w, "rani_member", "", -1, true)
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
