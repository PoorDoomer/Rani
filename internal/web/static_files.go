package web

import (
	"encoding/xml"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

func (s *Server) handleRobots(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Write([]byte("User-agent: *\nAllow: /\nDisallow: /staff/\nDisallow: /auth/\nDisallow: /api/\nSitemap: " + s.baseURL() + "/sitemap.xml\n"))
}

func (s *Server) handleSitemap(w http.ResponseWriter, r *http.Request) {
	type urlEntry struct {
		Loc string `xml:"loc"`
	}
	type urlset struct {
		XMLName xml.Name   `xml:"urlset"`
		Xmlns   string     `xml:"xmlns,attr"`
		URLs    []urlEntry `xml:"url"`
	}
	set := urlset{Xmlns: "http://www.sitemaps.org/schemas/sitemap/0.9"}
	set.URLs = append(set.URLs, urlEntry{Loc: s.baseURL() + "/"}, urlEntry{Loc: s.baseURL() + "/rules"})
	if boards, err := s.store.ListBoards(r.Context()); err == nil {
		for _, b := range boards {
			set.URLs = append(set.URLs, urlEntry{Loc: s.baseURL() + "/" + b.Slug + "/"})
		}
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=600")
	_, _ = w.Write([]byte(xml.Header))
	_ = xml.NewEncoder(w).Encode(set)
}

func (s *Server) handleManifest(w http.ResponseWriter, r *http.Request) {
	p := filepath.Join(s.cfg.StaticDir, "manifest.webmanifest")
	b, err := os.ReadFile(p)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/manifest+json")
	_, _ = w.Write(b)
}

var _ = strings.TrimSpace
