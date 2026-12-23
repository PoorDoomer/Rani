// Package web implements Rani's HTTP server, SSR pages, posting, moderation,
// optional OIDC member login, media delivery and SSE live updates.
package web

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/PoorDoomer/Rani/internal/abuse"
	"github.com/PoorDoomer/Rani/internal/config"
	"github.com/PoorDoomer/Rani/internal/identity"
	"github.com/PoorDoomer/Rani/internal/live"
	"github.com/PoorDoomer/Rani/internal/media"
	"github.com/PoorDoomer/Rani/internal/oidc"
	"github.com/PoorDoomer/Rani/internal/pass"
	"github.com/PoorDoomer/Rani/internal/staffauth"
	"github.com/PoorDoomer/Rani/internal/store"
)

const CSRFPlaceholder = "RANI_CSRF_PLACEHOLDER_TOKEN_000000000000"

type Server struct {
	cfg          *config.Config
	store        store.Store
	media        *media.Service
	oidc         *oidc.Client
	hub          *live.Hub
	presence     *live.Presence
	pages        map[string]*template.Template
	replyTmpl    *template.Template
	staticVer    string
	identity     *identity.Resolver
	csrfSecret   []byte
	sessionKey   []byte
	deleteSecret []byte
	ipSecret     []byte
	staffSess    *staffauth.SessionManager
	passSvc      *pass.Service
	pow          *abuse.PoW
	captcha      *abuse.Captcha
	limiter      *abuse.Limiter
	postLimiter  *abuse.Limiter
	cache        *PageCache
	startedAt    time.Time
	rateMu       sync.Mutex
	postWindow   []time.Time
}

var pageNames = []string{"home", "board", "catalog", "thread", "modlog", "staff_login", "staff_queue", "rules", "search", "error"}

func New(ctx context.Context, cfg *config.Config, st store.Store) (*Server, error) {
	s := &Server{
		cfg: cfg, store: st, hub: live.NewHub(), presence: live.NewPresence(),
		pages: map[string]*template.Template{}, cache: NewPageCache(), startedAt: time.Now().UTC(),
		csrfSecret: []byte(cfg.CSRFSecret), sessionKey: []byte(cfg.SessionSecret),
		deleteSecret: []byte(cfg.DeleteSecret), ipSecret: []byte(cfg.IPSecret),
		staffSess: staffauth.NewSessionManager([]byte(cfg.StaffSecret), 12*time.Hour),
		pow:       &abuse.PoW{Secret: []byte(cfg.PoWSecret), Difficulty: 3, TTL: 120 * time.Second},
		captcha:   &abuse.Captcha{Secret: []byte(cfg.CaptchaSecret), TTL: 300 * time.Second},
		limiter:   abuse.NewLimiter(0.5, 6), postLimiter: abuse.NewLimiter(0.15, 3),
	}
	mcfg := media.DefaultConfig(cfg.DataDir)
	if cfg.MediaMaxBytes > 0 {
		mcfg.MaxImageBytes = cfg.MediaMaxBytes
	}
	ms, err := media.New(mcfg)
	if err != nil {
		return nil, fmt.Errorf("media init: %w", err)
	}
	s.media = ms
	s.identity = &identity.Resolver{SecureSecret: []byte(cfg.TripcodeSecret), BoardSecret: []byte(cfg.BoardDailyKey)}
	ps, err := pass.New(30 * 24 * time.Hour)
	if err != nil {
		return nil, fmt.Errorf("pass init: %w", err)
	}
	s.passSvc = ps
	if err := s.loadTemplates(); err != nil {
		return nil, err
	}
	if cfg.OIDCIssuer != "" && cfg.OIDCClientID != "" && cfg.OIDCClientSecret != "" && cfg.OIDCClientSecret != "change-me" {
		c, err := oidc.New(ctx, oidc.Config{Issuer: cfg.OIDCIssuer, ClientID: cfg.OIDCClientID,
			ClientSecret: cfg.OIDCClientSecret, RedirectURL: cfg.OIDCRedirectURI, Scopes: cfg.OIDCScopes})
		if err != nil {
			log.Printf("oidc disabled (discovery failed): %v", err)
		} else {
			s.oidc = c
		}
	}
	return s, nil
}

func (s *Server) loadTemplates() error {
	base := filepath.Join(s.cfg.TemplatesDir, "base.html")
	if _, err := os.Stat(base); err != nil {
		return fmt.Errorf("templates not found in %s: %w", s.cfg.TemplatesDir, err)
	}
	replyPath := filepath.Join(s.cfg.TemplatesDir, "reply.html")
	for _, name := range pageNames {
		page := filepath.Join(s.cfg.TemplatesDir, name+".html")
		t, err := template.New("base.html").ParseFiles(base, replyPath, page)
		if err != nil {
			return fmt.Errorf("parse template %s: %w", name, err)
		}
		s.pages[name] = t
	}
	if rt, err := template.New("reply.html").ParseFiles(filepath.Join(s.cfg.TemplatesDir, "reply.html")); err == nil {
		s.replyTmpl = rt
	}
	// Static asset version from mtime of app.css (cache busting).
	if st, err := os.Stat(filepath.Join(s.cfg.StaticDir, "base.css")); err == nil {
		s.staticVer = fmt.Sprintf("%d", st.ModTime().Unix())
	} else {
		s.staticVer = "1"
	}
	return nil
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic("crypto/rand failed")
	}
	return hex.EncodeToString(b)
}

// Handler builds the HTTP router with security middleware and never logs raw IPs.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	s.routes(mux)
	return s.middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/static/") {
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			s.handleStatic(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	}))
}

func (s *Server) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: 200}
		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("panic on %s %s: %v", r.Method, r.URL.Path, rec)
				if !sw.wrote {
					http.Error(sw, "خطأ داخلي", http.StatusInternalServerError)
				}
			}
			log.Printf("%s %s -> %d (%s)", r.Method, r.URL.Path, sw.status, time.Since(start).Round(time.Millisecond))
		}()
		h := sw.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=()")
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; media-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'; object-src 'none'")
		if s.cfg.IsProd() {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		next.ServeHTTP(sw, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.wrote = true
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	w.wrote = true
	return w.ResponseWriter.Write(b)
}

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *Server) baseURL() string { return strings.TrimRight(s.cfg.BaseURL, "/") }
