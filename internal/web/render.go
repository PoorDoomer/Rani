package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"html/template"
	"log"
	"net/http"
	"time"
)

func (s *Server) buildBase(w http.ResponseWriter, r *http.Request, csrf string) baseData {
	b := baseData{CSRFToken: csrf, StaticVersion: s.staticVer}
	b.Meta.Canonical = s.baseURL() + r.URL.Path
	if m := s.currentMember(r); m != nil {
		b.Member = m
	}
	if st := s.currentStaff(r); st != nil {
		b.IsStaff = true
		b.StaffUsername = st.Username
		b.StaffRole = st.Role
	}
	b.Flash = s.takeFlash(w, r)
	if boards, err := s.store.ListBoards(r.Context()); err == nil {
		b.Boards = s.boardViews(boards)
	}
	if st, err := s.store.GetStats(r.Context()); err == nil {
		b.Stats = s.statsView(st)
	}
	return b
}

func (s *Server) viewBase(b baseData, title, desc string) baseData {
	b.Meta.Title = title
	b.Meta.Description = desc
	if b.Meta.Title == "" {
		b.Meta.Title = "TSWIR.ORG :: صور ، ضحَك ، و كلام زوين !"
	}
	return b
}

func (s *Server) renderTemplate(w http.ResponseWriter, r *http.Request, page string, data any) {
	t, ok := s.pages[page]
	if !ok {
		http.Error(w, "template missing", http.StatusInternalServerError)
		return
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "base.html", data); err != nil {
		log.Printf("render %s failed: %v", page, err)
		http.Error(w, "خطأ داخلي", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-store")
	_, _ = w.Write(buf.Bytes())
}

// serveCached renders anonymous pages into the in-memory page cache with an
// ETag and replaces a CSRF placeholder with the visitor's own token. Personal
// or flash responses bypass the cache entirely.
func (s *Server) serveCached(w http.ResponseWriter, r *http.Request, key, page string, build func(csrf string) (any, error)) {
	personal := s.currentMember(r) != nil || s.currentStaff(r) != nil || s.cookie(r, "rani_flash") != "" || hasDeleteCookie(r)
	csrf := s.csrfFor(w, r)
	if !personal {
		if body, etag, ok := s.cache.Get(key); ok {
			s.writeCached(w, r, body, etag, csrf)
			return
		}
	}
	renderCSRF := csrf
	if !personal {
		renderCSRF = CSRFPlaceholder
	}
	data, err := build(renderCSRF)
	if err != nil {
		log.Printf("build %s failed: %v", key, err)
		s.renderError(w, r, http.StatusNotFound, "الصفحة ما كايناش")
		return
	}
	t, ok := s.pages[page]
	if !ok {
		http.Error(w, "template missing", http.StatusInternalServerError)
		return
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "base.html", data); err != nil {
		log.Printf("render %s failed: %v", page, err)
		http.Error(w, "خطأ داخلي", http.StatusInternalServerError)
		return
	}
	if personal {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "private, no-store")
		_, _ = w.Write(buf.Bytes())
		return
	}
	body := buf.Bytes()
	s.cache.Put(key, body)
	_, etag, _ := s.cache.Get(key)
	s.writeCached(w, r, body, etag, csrf)
}

func (s *Server) writeCached(w http.ResponseWriter, r *http.Request, body []byte, etag, csrf string) {
	h := w.Header()
	h.Set("ETag", etag)
	h.Set("Cache-Control", "public, max-age=3, stale-while-revalidate=30, stale-if-error=300")
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Type", "text/html; charset=utf-8")
	out := bytes.ReplaceAll(body, []byte(CSRFPlaceholder), []byte(csrf))
	_, _ = w.Write(out)
}

func etagOf(b []byte) string {
	sum := sha256.Sum256(b)
	return `"` + hex.EncodeToString(sum[:12]) + `"`
}

func (s *Server) renderError(w http.ResponseWriter, r *http.Request, code int, msg string) {
	csrf := s.csrfFor(w, r)
	data := ErrorData{baseData: s.viewBase(s.buildBase(w, r, csrf), "خطأ | TSWIR.ORG", msg), Code: code, Message: msg}
	t, ok := s.pages["error"]
	if !ok {
		http.Error(w, msg, code)
		return
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "base.html", data); err != nil {
		http.Error(w, msg, code)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_, _ = w.Write(buf.Bytes())
}

func (s *Server) redirectFlash(w http.ResponseWriter, r *http.Request, to, msg string) {
	if msg != "" {
		s.setFlash(w, msg)
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

var _ = template.HTMLEscapeString
var _ = time.Now
