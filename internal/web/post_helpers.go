package web

import (
	"net/http"
	"strings"
	"time"

	"github.com/PoorDoomer/Rani/internal/abuse"
	"github.com/PoorDoomer/Rani/internal/identity"
)

func hasDeleteCookie(r *http.Request) bool {
	for _, c := range r.Cookies() {
		if strings.HasPrefix(c.Name, "rani_del_") {
			return true
		}
	}
	return false
}

func verifyDelete(token string, hash []byte) bool {
	return identity.VerifyDeleteToken(token, hash)
}

func useHandle(r *http.Request) bool {
	v := r.FormValue("use_handle")
	return v == "1" || v == "on" || v == "true"
}

func (s *Server) fillFormTokens(powChallenge *string, powDifficulty *int, powExpires *int64, powSig *string, captchaToken *string, captchaQuestion *string, now time.Time) {
	ch := s.issuePoW(now)
	*powChallenge = ch.ID
	*powDifficulty = ch.Difficulty
	*powExpires = ch.ExpiresAt
	*powSig = ch.Sig
	tok, a, b := s.captcha.Issue(now)
	*captchaToken = tok
	*captchaQuestion = abuse.QuestionAr(a, b)
}

// fillFormFields emits placeholder tokens for cached anonymous pages (fresh
// tokens are injected per response in writeCached), or real tokens otherwise.
func (s *Server) fillFormFields(placeholder bool, powChallenge *string, powDifficulty *int, powExpires *int64, powSig *string, captchaToken *string, captchaQuestion *string, now time.Time) {
	if placeholder {
		*powChallenge = PowChallengePlaceholder
		*powDifficulty = 0
		*powExpires = 0
		*powSig = PowSigPlaceholder
		*captchaToken = CaptchaTokenPlaceholder
		*captchaQuestion = CaptchaQuestionPlaceholder
		return
	}
	s.fillFormTokens(powChallenge, powDifficulty, powExpires, powSig, captchaToken, captchaQuestion, now)
}

// verifyAntiAbuse accepts either a solved PoW or a signed No-JS CAPTCHA.
func (s *Server) verifyAntiAbuse(r *http.Request) bool {
	now := time.Now()
	nonce := strings.TrimSpace(r.FormValue("pow_nonce"))
	if nonce != "" {
		var expires int64
		expires = parseInt64(r.FormValue("pow_expires"))
		diff := int(parseInt64(r.FormValue("pow_difficulty")))
		ch := abuse.Challenge{ID: r.FormValue("pow_challenge"), Difficulty: diff, ExpiresAt: expires, Sig: r.FormValue("pow_sig")}
		if s.pow.Verify(now, ch, nonce) == nil {
			return true
		}
	}
	token := r.FormValue("captcha_token")
	answer := r.FormValue("captcha_answer")
	if token != "" && answer != "" && s.captcha.Verify(now, token, answer) {
		return true
	}
	return false
}
