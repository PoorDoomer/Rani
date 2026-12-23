package web

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

func (s *Server) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /{$}", s.handleHome)
	mux.HandleFunc("GET /rules", s.handleRules)
	mux.HandleFunc("GET /search", s.handleSearch)
	mux.HandleFunc("GET /modlog", s.handleModlog)
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("GET /robots.txt", s.handleRobots)
	mux.HandleFunc("GET /sitemap.xml", s.handleSitemap)
	mux.HandleFunc("GET /{slug}/", s.handleBoard)
	mux.HandleFunc("GET /{slug}/catalog", s.handleCatalog)
	mux.HandleFunc("GET /{slug}/thread/{id}", s.handleThread)
	mux.HandleFunc("POST /{slug}/threads", s.handleCreateThread)
	mux.HandleFunc("POST /{slug}/thread/{id}/reply", s.handleReply)
	mux.HandleFunc("POST /{slug}/post/{id}/delete", s.handleDeleteOwnPost)
	mux.HandleFunc("POST /{slug}/post/{id}/report", s.handleReport)

	mux.HandleFunc("GET /media/f/{hash}", s.handleMediaFull)
	mux.HandleFunc("GET /media/t/{hash}", s.handleMediaThumb)

	mux.HandleFunc("GET /api/v1/live/{slug}/thread/{id}", s.handleLiveThread)
	mux.HandleFunc("GET /api/v1/boards/{slug}/threads/{id}/posts", s.handleThreadPosts)
	mux.HandleFunc("GET /api/v1/challenge", s.handleAPIChallenge)
	mux.HandleFunc("POST /api/v1/passes/issue", s.handleAPIPassIssue)

	mux.HandleFunc("GET /staff/login", s.handleStaffLoginGet)
	mux.HandleFunc("POST /staff/login", s.handleStaffLoginPost)
	mux.HandleFunc("POST /staff/logout", s.handleStaffLogout)
	mux.HandleFunc("GET /staff/queue", s.handleStaffQueue)
	mux.HandleFunc("POST /staff/action", s.handleStaffAction)

	mux.HandleFunc("GET /auth/member/login", s.handleMemberLogin)
	mux.HandleFunc("GET /auth/member/callback", s.handleMemberCallback)
	mux.HandleFunc("POST /auth/member/logout", s.handleMemberLogout)
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if err := s.store.Ping(r.Context()); err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "service": "rani"})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "service": "rani", "time": time.Now().UTC().Format(time.RFC3339)})
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	rel := r.URL.Path[len("/static/"):]
	clean := filepath.Clean("/" + rel)
	if clean == "/" || clean == "/." {
		http.NotFound(w, r)
		return
	}
	path := filepath.Join(s.cfg.StaticDir, filepath.FromSlash(clean))
	if fi, err := os.Stat(path); err != nil || fi.IsDir() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=3600")
	http.ServeFile(w, r, path)
}
