package web

import (
	"bytes"
	"encoding/json"
	"html/template"
	"log"
	"net/http"
	"strconv"

	"github.com/PoorDoomer/Rani/internal/domain"
)

// renderReplies renders reply posts with the shared reply.html partial.
func (s *Server) renderReplies(posts []domain.Post, boardSlug string, backlinks map[int64][]int64, csrf string, r *http.Request) template.HTML {
	if s.replyTmpl == nil || len(posts) == 0 {
		return ""
	}
	var buf bytes.Buffer
	for i := range posts {
		p := posts[i]
		if p.IsOP {
			continue
		}
		canDelete := false
		if r != nil && p.DeleteTokenHash != nil {
			tok := s.cookie(r, "rani_del_"+strconv.FormatInt(p.PostNo, 10))
			canDelete = tok != "" && verifyDelete(tok, p.DeleteTokenHash)
		}
		pv := s.postView(p, boardSlug, canDelete)
		rd := ReplyData{Post: pv, Backlinks: backlinks[p.PostNo], CSRFToken: csrf}
		if err := s.replyTmpl.ExecuteTemplate(&buf, "reply", rd); err != nil {
			log.Printf("render reply %d: %v", p.PostNo, err)
			continue
		}
	}
	return template.HTML(buf.String())
}

// handleThreadPosts returns reply fragments after ?after=N for live SSE updates.
func (s *Server) handleThreadPosts(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	board, err := s.loadBoard(r.Context(), slug)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.NotFound(w, r)
		return
	}
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	thread, posts, err := s.store.GetThread(r.Context(), board.ID, id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	var fresh []domain.Post
	var last int64 = after
	for _, p := range posts {
		if p.IsOP || p.PostNo <= after {
			continue
		}
		fresh = append(fresh, p)
		if p.PostNo > last {
			last = p.PostNo
		}
	}
	csrf := s.csrfFor(w, r)
	htmlOut := string(s.renderReplies(fresh, slug, buildBacklinks(posts), csrf, r))
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"reply_count": thread.ReplyCount, "last_post_no": last, "html": htmlOut,
	})
}
