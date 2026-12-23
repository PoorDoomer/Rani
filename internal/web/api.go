package web

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"time"

	"github.com/PoorDoomer/Rani/internal/abuse"
	"github.com/PoorDoomer/Rani/internal/live"
	"github.com/PoorDoomer/Rani/internal/media"
)

var hashRe = regexp.MustCompile(`^[a-f0-9]{64}$`)

func (s *Server) handleMediaFull(w http.ResponseWriter, r *http.Request) {
	s.serveMedia(w, r, r.PathValue("hash"), false)
}

func (s *Server) handleMediaThumb(w http.ResponseWriter, r *http.Request) {
	s.serveMedia(w, r, r.PathValue("hash"), true)
}

func (s *Server) serveMedia(w http.ResponseWriter, r *http.Request, hash string, thumb bool) {
	if !hashRe.MatchString(hash) {
		http.NotFound(w, r)
		return
	}
	m, err := s.store.GetMedia(r.Context(), hash)
	if err != nil || m == nil || m.IsBanned {
		http.NotFound(w, r)
		return
	}
	rel := media.FullRelPathForMime(m.MimeType, hash)
	if thumb {
		rel = media.ThumbRelPath(hash)
	}
	rc, err := s.media.OpenBlob(rel)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", m.MimeType)
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cross-Origin-Resource-Policy", "cross-origin")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "public, max-age=31536000, immutable")
	h.Set("ETag", `"`+hash+(map[bool]string{true: "-t", false: "-f"})[thumb]+`"`)
	if r.Header.Get("If-None-Match") == h.Get("ETag") {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	_, _ = w.Write(data)
}

func (s *Server) handleLiveThread(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	idStr := r.PathValue("id")
	if !slugRe.MatchString(slug) {
		http.NotFound(w, r)
		return
	}
	threadID := parseInt64(idStr)
	board, err := s.loadBoard(r.Context(), slug)
	if err != nil || threadID <= 0 {
		http.NotFound(w, r)
		return
	}
	thread, _, err := s.store.GetThread(r.Context(), board.ID, threadID)
	if err != nil || thread == nil {
		http.NotFound(w, r)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache, no-transform")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	key := slug + ":" + idStr
	ch, cancel := s.hub.Subscribe(key)
	defer cancel()
	peer := randomHex(8)
	s.presence.Touch(peer, time.Now().Unix())
	hello, _ := json.Marshal(live.Event{ReplyCount: thread.ReplyCount})
	fmt.Fprintf(w, "event: update\ndata: %s\n\n", hello)
	flusher.Flush()
	heartbeat := time.NewTicker(25 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			b, _ := json.Marshal(ev)
			fmt.Fprintf(w, "event: update\ndata: %s\n\n", b)
			flusher.Flush()
		case <-heartbeat.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

var _ = live.Event{}

func (s *Server) handleAPIChallenge(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	ch := s.issuePoW(now)
	tok, a, b := s.captcha.Issue(now)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"pow":     map[string]any{"challenge": ch.ID, "difficulty": ch.Difficulty, "expires": ch.ExpiresAt, "sig": ch.Sig},
		"captcha": map[string]any{"token": tok, "question": abuse.QuestionAr(a, b)},
	})
}

func (s *Server) handleAPIPassIssue(w http.ResponseWriter, r *http.Request) {
	provided := r.Header.Get("X-Pass-Issue-Secret")
	if provided == "" || subtle.ConstantTimeCompare([]byte(provided), []byte(s.cfg.PassIssueSecret)) != 1 {
		http.Error(w, `{"error":"forbidden"}`, http.StatusForbidden)
		return
	}
	var req struct {
		Count int `json:"count"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&req)
	if req.Count <= 0 {
		req.Count = 10
	}
	if req.Count > 100 {
		req.Count = 100
	}
	tokens, err := s.passSvc.IssueBatch(req.Count)
	if err != nil {
		http.Error(w, `{"error":"issue failed"}`, http.StatusInternalServerError)
		return
	}
	out := make([]string, 0, len(tokens))
	for _, t := range tokens {
		out = append(out, string(t))
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"tokens": out})
}
