package web

import (
	"net/http"
	"strings"
)

// staticPages are server-rendered documents (rules, privacy, terms, ...).
// Each has a template templates/page_<slug>.html.
var staticPages = map[string]string{
	"pravidla":     "Pravidla",
	"soukromi":     "Ochrana soukromí",
	"podminky":     "Podmínky používání",
	"provozovatel": "Provozovatel a financování",
	"instalace":    "Instalace aplikace",
}

func (s *Server) handleStaticPage(w http.ResponseWriter, r *http.Request) {
	slug := strings.TrimPrefix(r.URL.Path, "/")
	title, ok := staticPages[slug]
	if !ok {
		s.handleNotFound(w, r)
		return
	}
	s.render(w, r, 200, "page_"+slug, Page{Title: title + " – hlas.", Data: s.cfg})
}

func (s *Server) serveAsset(w http.ResponseWriter, r *http.Request, name string, cache string) {
	a, ok := s.assets[name]
	if !ok {
		s.handleNotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", a.ctype)
	h.Set("Cache-Control", cache)
	h.Set("Vary", "Accept-Encoding")
	if a.gz != nil && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		h.Set("Content-Encoding", "gzip")
		w.Write(a.gz)
		return
	}
	w.Write(a.body)
}

// Static files are referenced with ?v=<content hash>, so they can be cached
// for a year; a changed file gets a new URL.
func (s *Server) handleAsset(w http.ResponseWriter, r *http.Request) {
	cache := "public, max-age=3600"
	if r.URL.Query().Get("v") == s.assetVer {
		cache = "public, max-age=31536000, immutable"
	}
	s.serveAsset(w, r, r.PathValue("file"), cache)
}

func (s *Server) handleRootAsset(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.serveAsset(w, r, name, "public, max-age=86400")
	}
}

// The service worker must be served from the root to control the whole site.
// Its body embeds the asset version so a new deploy installs a new worker.
func (s *Server) handleSW(w http.ResponseWriter, r *http.Request) {
	a := s.assets["sw.js"]
	body := strings.ReplaceAll(string(a.body), "__VERSION__", s.assetVer)
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write([]byte(body))
}
