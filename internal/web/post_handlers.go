package web

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/PoorDoomer/Rani/internal/domain"
	"github.com/PoorDoomer/Rani/internal/live"
	"github.com/PoorDoomer/Rani/internal/pass"
	"github.com/PoorDoomer/Rani/internal/store"
)

func (s *Server) setDeleteCookie(w http.ResponseWriter, postNo int64, token string) {
	s.setCookie(w, "rani_del_"+strconv.FormatInt(postNo, 10), token, 7*24*3600, true)
}

func (s *Server) postGuard(w http.ResponseWriter, r *http.Request, board *domain.Board) (ok bool, msg string) {
	now := time.Now()
	tok := s.blindToken(r)
	if !s.limiter.Allow(tok, now) {
		return false, "بزاف ديال المحاولات. تسنى شوية و عاود."
	}
	passOK := false
	passToken := r.Header.Get("X-Pass-Token")
	if passToken == "" {
		passToken = s.cookie(r, "rani_pass")
	}
	if passToken != "" {
		if m, sig, err := pass.DecodeToken(passToken); err == nil && s.passSvc.Redeem(m, sig, now) == nil {
			passOK = true
			s.setCookie(w, "rani_pass", "", -1, true)
		}
	}
	if !passOK && !s.verifyAntiAbuse(r) {
		return false, "خاصك تحل التحقق (PoW ولا الحساب) قبل ما تصيفط."
	}
	if ban, _ := s.store.FindBan(r.Context(), tok, board.Slug, now); ban != nil {
		return false, "نتا معطل مؤقتا من هاد البورد."
	}
	return true, ""
}

func (s *Server) handleCreateThread(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	board, err := s.loadBoard(r.Context(), slug)
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "البورد ما كاينش")
		return
	}
	back := "/" + slug + "/"
	if err := s.parsePostForm(w, r); err != nil {
		s.redirectFlash(w, r, back, "الطلب كبير بزاف.")
		return
	}
	name := r.FormValue("name")
	comment := r.FormValue("comment")
	subject := subjectFor(r, true)
	if !s.verifyCSRF(r, r.FormValue("csrf_token")) {
		s.renderBoardError(w, r, board, slug, false, subject, name, comment, "انتهت صلاحية الجلسة. عاود جرب.")
		return
	}
	if r.FormValue("website") != "" {
		s.redirectFlash(w, r, back, "")
		return
	}
	if ok, msg := s.postGuard(w, r, board); !ok {
		s.renderBoardError(w, r, board, slug, false, subject, name, comment, msg)
		return
	}
	op, token, err := s.buildPost(r.Context(), board, r, 0, true)
	if err != nil {
		s.renderBoardError(w, r, board, slug, false, subject, name, comment, err.Error())
		return
	}
	if useHandle(r) {
		if m := s.currentMember(r); m != nil {
			op.VerifiedHandle = m.Handle
		}
	}
	now := time.Now().UTC()
	thread := &domain.Thread{BoardID: board.ID, Subject: subject, Status: "active", CreatedAt: now, BumpedAt: now}
	archived, err := s.store.CreateThread(r.Context(), board, thread, op)
	if err != nil {
		s.redirectFlash(w, r, back, "ما قدرناش ننشرو الموضوع. عاود جرب.")
		return
	}
	if op.PostNo == 0 {
		op.PostNo = thread.ID
	}
	s.recordPost(now)
	s.setDeleteCookie(w, op.PostNo, token)
	s.cache.Clear()
	for _, id := range archived {
		s.hub.Publish(fmt.Sprintf("%s:%d", slug, id), live.Event{Type: "archived"})
	}
	s.redirectFlash(w, r, fmt.Sprintf("/%s/thread/%d", slug, op.PostNo), "تنشر الموضوع بنجاح! 🎉")
}

func (s *Server) handleReply(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	board, err := s.loadBoard(r.Context(), slug)
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "البورد ما كاينش")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		s.renderError(w, r, http.StatusNotFound, "الموضوع ما كاينش")
		return
	}
	threadURL := fmt.Sprintf("/%s/thread/%d", slug, id)
	if err := s.parsePostForm(w, r); err != nil {
		s.redirectFlash(w, r, threadURL, "الطلب كبير بزاف.")
		return
	}
	formName := r.FormValue("name")
	formBody := r.FormValue("comment")
	if !s.verifyCSRF(r, r.FormValue("csrf_token")) {
		s.renderThreadError(w, r, board, id, formName, formBody, "انتهت صلاحية الجلسة. عاود جرب.")
		return
	}
	if r.FormValue("website") != "" {
		s.redirectFlash(w, r, threadURL, "")
		return
	}
	th, _, err := s.store.GetThread(r.Context(), board.ID, id)
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "الموضوع ما كاينش")
		return
	}
	if th.IsLocked {
		s.redirectFlash(w, r, threadURL, "هاد الموضوع مسدود.")
		return
	}
	if ok, msg := s.postGuard(w, r, board); !ok {
		s.renderThreadError(w, r, board, id, formName, formBody, msg)
		return
	}
	post, token, err := s.buildPost(r.Context(), board, r, id, false)
	if err != nil {
		s.renderThreadError(w, r, board, id, formName, formBody, err.Error())
		return
	}
	if useHandle(r) {
		if m := s.currentMember(r); m != nil {
			post.VerifiedHandle = m.Handle
		}
	}
	bump := r.FormValue("sage") == ""
	updated, err := s.store.CreateReply(r.Context(), board, post, bump)
	if err != nil {
		if err == store.ErrThreadLocked {
			s.redirectFlash(w, r, threadURL, "هاد الموضوع مسدود.")
			return
		}
		s.redirectFlash(w, r, threadURL, "ما قدرناش نزيدو الرد. عاود جرب.")
		return
	}
	s.recordPost(time.Now())
	s.setDeleteCookie(w, post.PostNo, token)
	s.cache.Clear()
	replyHTML := string(s.renderReplies([]domain.Post{*post}, slug, map[int64][]int64{}, r.FormValue("csrf_token"), r))
	s.hub.Publish(fmt.Sprintf("%s:%d", slug, id), live.Event{ReplyCount: updated.ReplyCount, PostNo: post.PostNo, Type: "reply", HTML: replyHTML})
	s.redirectFlash(w, r, fmt.Sprintf("%s#p%d", threadURL, post.PostNo), "")
}

func (s *Server) handleDeleteOwnPost(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	board, err := s.loadBoard(r.Context(), slug)
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "البورد ما كاينش")
		return
	}
	postNo, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || postNo <= 0 {
		s.renderError(w, r, http.StatusNotFound, "المشاركة ما كايناش")
		return
	}
	if err := r.ParseForm(); err != nil || !s.verifyCSRF(r, r.FormValue("csrf_token")) {
		s.renderError(w, r, http.StatusForbidden, "طلب ماشي مقبول")
		return
	}
	post, err := s.store.GetPost(r.Context(), board.ID, postNo)
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "المشاركة ما كايناش")
		return
	}
	token := s.cookie(r, "rani_del_"+strconv.FormatInt(postNo, 10))
	if token == "" || !verifyDelete(token, post.DeleteTokenHash) {
		s.renderError(w, r, http.StatusForbidden, "ما عندكش الحق تحيد هاد المشاركة")
		return
	}
	if _, err := s.store.DeletePost(r.Context(), board.ID, postNo); err != nil {
		s.renderError(w, r, http.StatusInternalServerError, "ما قدرناش نحييدو المشاركة")
		return
	}
	s.setCookie(w, "rani_del_"+strconv.FormatInt(postNo, 10), "", -1, true)
	s.cache.Clear()
	if post.IsOP {
		s.hub.Publish(fmt.Sprintf("%s:%d", slug, post.ThreadID), live.Event{Type: "deleted"})
		s.redirectFlash(w, r, "/"+slug+"/", "تحيد الموضوع.")
		return
	}
	s.hub.Publish(fmt.Sprintf("%s:%d", slug, post.ThreadID), live.Event{Type: "deleted"})
	s.redirectFlash(w, r, fmt.Sprintf("/%s/thread/%d", slug, post.ThreadID), "تحيد الرد.")
}

func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	board, err := s.loadBoard(r.Context(), slug)
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, "البورد ما كاينش")
		return
	}
	postNo, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	back := "/" + slug + "/"
	_ = r.ParseForm()
	if !s.verifyCSRF(r, r.FormValue("csrf_token")) {
		s.redirectFlash(w, r, back, "انتهت صلاحية الجلسة.")
		return
	}
	if !s.limiter.Allow("report:"+s.blindToken(r), time.Now()) {
		s.redirectFlash(w, r, back, "بزاف ديال التبليغات. تسنى شوية.")
		return
	}
	post, err := s.store.GetPost(r.Context(), board.ID, postNo)
	if err != nil {
		s.redirectFlash(w, r, back, "المشاركة ما كايناش.")
		return
	}
	rep := &domain.Report{BoardID: board.ID, PostNo: postNo, ThreadID: post.ThreadID,
		Category: cleanText(r.FormValue("category"), 32), Reason: cleanText(r.FormValue("reason"), 500), Status: "open"}
	if rep.Category == "" {
		rep.Category = "other"
	}
	_ = s.store.CreateReport(r.Context(), rep)
	back = fmt.Sprintf("/%s/thread/%d", slug, post.ThreadID)
	s.redirectFlash(w, r, back, "شكرا، التبليغ وصل للإدارة.")
}
