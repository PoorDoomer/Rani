package web

import (
	"crypto/subtle"
	"errors"
	"html/template"
	"net/http"
	"strings"
	"time"

	"github.com/PoorDoomer/Rani/internal/staffauth"
	"github.com/PoorDoomer/Rani/internal/store"
)

func (s *Server) requireStaff(w http.ResponseWriter, r *http.Request) *staffSessionInfo {
	st := s.currentStaff(r)
	if st == nil {
		http.Redirect(w, r, "/staff/login", http.StatusSeeOther)
		return nil
	}
	return st
}

func (s *Server) handleStaffLoginGet(w http.ResponseWriter, r *http.Request) {
	s.serveCached(w, r, "staff_login", "staff_login", func(csrf string) (any, error) {
		b := s.viewBase(s.buildBase(w, r, csrf), "دخول الإشراف - RANI", "دخول فريق الإشراف")
		n, _ := s.store.CountStaff(r.Context())
		return StaffLoginData{baseData: b, NeedsSetup: n == 0}, nil
	})
}

func (s *Server) handleStaffLoginPost(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	if !s.verifyCSRF(r, r.FormValue("csrf_token")) {
		s.renderStaffLoginError(w, r, "انتهت صلاحية الجلسة، عاود جرب.")
		return
	}
	username := strings.TrimSpace(r.FormValue("username"))
	password := r.FormValue("password")
	totp := strings.TrimSpace(r.FormValue("totp"))
	// Constant-ish flow: always run a password verification to avoid trivial user enumeration.
	user, err := s.store.GetStaffByUsername(r.Context(), username)
	var hash string
	if err == nil && user != nil {
		hash = user.PasswordHash
	} else {
		hash = "$argon2id$v=19$m=65536,t=2,p=2$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	}
	pwOK := staffauth.VerifyPassword(password, hash)
	if err != nil || user == nil || user.Disabled || !pwOK {
		s.renderStaffLoginError(w, r, "اسم المستخدم ولا كلمة السر غالطة.")
		return
	}
	if user.TOTPSecret != "" && !staffauth.VerifyTOTP(user.TOTPSecret, totp, time.Now(), 1) {
		s.renderStaffLoginError(w, r, "كود TOTP غالط ولا ناقص.")
		return
	}
	tok, err := s.staffSess.Issue(user.Username, user.Role, time.Now())
	if err != nil {
		s.renderStaffLoginError(w, r, "ما قدرناش نخلقو جلسة.")
		return
	}
	s.setCookie(w, "rani_staff", tok, 12*3600, true)
	s.redirectFlash(w, r, "/staff/queue", "مرحبا "+user.Username+" 🛡")
}

func (s *Server) renderStaffLoginError(w http.ResponseWriter, r *http.Request, msg string) {
	csrf := s.csrfFor(w, r)
	b := s.viewBase(s.buildBase(w, r, csrf), "دخول الإشراف - RANI", "دخول فريق الإشراف")
	n, _ := s.store.CountStaff(r.Context())
	s.renderTemplate(w, r, "staff_login", StaffLoginData{baseData: b, Error: msg, NeedsSetup: n == 0})
}

func (s *Server) handleStaffLogout(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	if s.verifyCSRF(r, r.FormValue("csrf_token")) {
		s.setCookie(w, "rani_staff", "", -1, true)
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) handleStaffQueue(w http.ResponseWriter, r *http.Request) {
	st := s.requireStaff(w, r)
	if st == nil {
		return
	}
	csrf := s.csrfFor(w, r)
	b := s.viewBase(s.buildBase(w, r, csrf), "لوحة الإشراف - RANI", "طابور التبليغات")
	data := StaffQueueData{baseData: b}
	reports, err := s.store.ListReports(r.Context(), "open", 100)
	if err == nil {
		for _, rep := range reports {
			rv := ReportView{
				ID: rep.ID, PostNo: rep.PostNo, ThreadID: rep.ThreadID, Category: rep.Category,
				Reason: rep.Reason, Status: rep.Status, CreatedAtText: rep.CreatedAt.UTC().Format("2006-01-02 15:04"),
			}
			if post, perr := s.store.GetPost(r.Context(), rep.BoardID, rep.PostNo); perr == nil && post != nil {
				rv.PostAuthor = post.AuthorName
				rv.PostBody = template.HTML(post.BodyHTML)
				rv.Media = s.mediaView(post.Media)
			}
			data.Reports = append(data.Reports, rv)
		}
	}
	// Fill board slugs for reports.
	if boards, err := s.store.ListBoards(r.Context()); err == nil {
		byID := map[int16]string{}
		for _, bb := range boards {
			byID[bb.ID] = bb.Slug
		}
		for i := range reports {
			data.Reports[i].BoardSlug = byID[reports[i].BoardID]
		}
	}
	s.renderTemplate(w, r, "staff_queue", data)
}

func staffTag(secret []byte, role, username string) string {
	tag := hmacHex(secret, "stafftag", username)
	if len(tag) > 6 {
		tag = tag[:6]
	}
	return role + "-" + tag
}

var _ = errors.Is
var _ = store.ErrNotFound
var _ = subtle.ConstantTimeCompare
