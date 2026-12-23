package web

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/PoorDoomer/Rani/internal/domain"
	"github.com/PoorDoomer/Rani/internal/live"
)

func (s *Server) handleStaffAction(w http.ResponseWriter, r *http.Request) {
	st := s.requireStaff(w, r)
	if st == nil {
		return
	}
	_ = r.ParseForm()
	if !s.verifyCSRF(r, r.FormValue("csrf_token")) {
		s.redirectFlash(w, r, "/staff/login", "انتهت صلاحية الجلسة.")
		return
	}
	action := strings.TrimSpace(r.FormValue("action"))
	slug := strings.TrimSpace(r.FormValue("board"))
	postNo := parseInt64(r.FormValue("post_no"))
	threadID := parseInt64(r.FormValue("thread_id"))
	reportID := parseInt64(r.FormValue("report_id"))
	reason := cleanText(r.FormValue("reason"), 200)
	if reason == "" {
		reason = "غير مذكور"
	}
	role := st.Role
	canModerate := role == "mod" || role == "gmod" || role == "admin"
	board, berr := s.store.GetBoardBySlug(r.Context(), slug)
	if berr != nil || board == nil {
		s.redirectFlash(w, r, "/staff/queue", "البورد ماشي صحيح.")
		return
	}
	tag := staffTag([]byte(s.cfg.StaffSecret), role, st.Username)
	entry := func(action string, postNo, threadID int64, slug, reason string) {
		_ = s.store.AddModLog(r.Context(), &domain.ModLogEntry{Action: action, BoardSlug: slug, PostNo: postNo, ThreadID: threadID, Reason: reason, StaffTag: tag})
	}
	msg := ""
	switch action {
	case "delete", "delete_file":
		if postNo <= 0 {
			s.redirectFlash(w, r, "/staff/queue", "رقم المشاركة ناقص.")
			return
		}
		post, err := s.store.GetPost(r.Context(), board.ID, postNo)
		if err != nil {
			s.redirectFlash(w, r, "/staff/queue", "المشاركة ما كايناش.")
			return
		}
		if action == "delete" {
			_, err = s.store.DeletePost(r.Context(), board.ID, postNo)
			entry("delete_post", postNo, post.ThreadID, slug, reason)
			msg = "تحيدت المشاركة."
		} else {
			_, err = s.store.DeletePostFile(r.Context(), board.ID, postNo)
			entry("delete_file", postNo, post.ThreadID, slug, reason)
			msg = "تحيدت الصورة/الملف."
		}
		if err != nil {
			s.redirectFlash(w, r, "/staff/queue", "ما قدرناش ننفذو العملية.")
			return
		}
		s.publishUpdate(slug, post.ThreadID)
		s.cache.Clear()
	case "lock", "unlock", "sticky", "unsticky":
		if !canModerate {
			s.redirectFlash(w, r, "/staff/queue", "الصلاحيات ما كافيينش.")
			return
		}
		if threadID <= 0 {
			threadID = postNo
		}
		if threadID <= 0 {
			s.redirectFlash(w, r, "/staff/queue", "رقم الموضوع ناقص.")
			return
		}
		var sp, sl *bool
		if action == "sticky" || action == "unsticky" {
			v := action == "sticky"
			sp = &v
		} else {
			v := action == "lock"
			sl = &v
		}
		if err := s.store.SetThreadFlags(r.Context(), board.ID, threadID, sp, sl); err != nil {
			s.redirectFlash(w, r, "/staff/queue", "الموضوع ما كاينش.")
			return
		}
		entry(action, 0, threadID, slug, reason)
		s.publishUpdate(slug, threadID)
		s.cache.Clear()
		msg = "تم تحديث الموضوع."
	case "resolve_report":
		if reportID > 0 {
			_ = s.store.ResolveReport(r.Context(), reportID)
			entry("resolve_report", 0, 0, slug, reason)
		}
		msg = "تم إغلاق التبليغ."
		s.cache.Clear()
	case "ban":
		if !canModerate {
			s.redirectFlash(w, r, "/staff/queue", "الصلاحيات ما كافيينش.")
			return
		}
		if postNo <= 0 {
			s.redirectFlash(w, r, "/staff/queue", "بان عليك تختار مشاركة.")
			return
		}
		post, err := s.store.GetPost(r.Context(), board.ID, postNo)
		if err != nil || len(post.IPTokenHash) == 0 {
			s.redirectFlash(w, r, "/staff/queue", "المشاركة ما كايناش.")
			return
		}
		hours := int(parseInt64(r.FormValue("hours")))
		if hours <= 0 {
			hours = 24
		}
		if hours > 720 {
			hours = 720
		}
		scopeBoard := slug
		if (role == "gmod" || role == "admin") && r.FormValue("scope") == "global" {
			scopeBoard = ""
		}
		now := time.Now().UTC()
		ban := &domain.Ban{TokenHash: string(post.IPTokenHash), Scope: map[bool]string{true: "global", false: "board"}[scopeBoard == ""],
			BoardSlug: scopeBoard, Reason: reason, CreatedAt: now, ExpiresAt: now.Add(time.Duration(hours) * time.Hour)}
		if err := s.store.CreateBan(r.Context(), ban); err != nil {
			s.redirectFlash(w, r, "/staff/queue", "ما قدرناش نسجلو البان.")
			return
		}
		entry("ban", postNo, post.ThreadID, slug, reason+" ("+strconv.Itoa(hours)+"h)")
		msg = "تسجل البان (token أعمى، بلا IP)."
		s.cache.Clear()
	default:
		s.redirectFlash(w, r, "/staff/queue", "عملية غير معروفة.")
		return
	}
	s.redirectFlash(w, r, "/staff/queue", msg)
}

func (s *Server) publishUpdate(slug string, threadID int64) {
	// Ask connected viewers to refresh; reply count not needed for mod actions.
	key := slug + ":" + strconv.FormatInt(threadID, 10)
	s.hub.Publish(key, live.Event{Type: "mod"})
}
