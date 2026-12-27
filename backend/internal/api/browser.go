package api

import (
	"context"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
)

const webScopeHeader = "X-Vitae-Web-Session"

func (s *Server) browserTokens(w http.ResponseWriter, r *http.Request) {
	s.withWebSession(w, r, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			id := r.PathValue("id")
			if !validID(id) {
				s.storeError(w, r, store.ErrValidation)
				return
			}
			if err := s.store.RevokePersonalToken(r.Context(), id); err != nil {
				s.storeError(w, r, err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		items, err := s.store.ListTokens(r.Context(), s.auth.Fingerprint(), s.now().UTC())
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		s.writeJSON(w, r, 200, map[string]any{"items": items})
	})
}

func (s *Server) browserBootstrap(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r, s.config.TrustProxy) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	session, valid := s.browserSession(r)
	if !valid || session.WebID == "" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	s.writeJSON(w, r, http.StatusOK, map[string]string{"id": session.WebID})
}

// Never fall back from bearer credentials to cookies. Each tab must send
// the session it opened with, including on a retry after another tab signs in.
func (s *Server) withWebSession(w http.ResponseWriter, r *http.Request, next http.HandlerFunc) {
	if !sameOrigin(r, s.config.TrustProxy) || len(r.Header.Values("Authorization")) != 0 || len(r.Header.Values(webScopeHeader)) != 1 {
		s.writeAPIError(w, r, apiError{status: 403, code: "cross_origin", message: "Use this server’s web app."})
		return
	}
	session, valid := s.browserSession(r)
	if !valid || session.WebID == "" || session.WebID != r.Header.Get(webScopeHeader) {
		s.writeAPIError(w, r, apiError{status: 401, code: "unauthorized", message: "Sign in to Vitae again."})
		return
	}
	identity := domain.Identity{ID: session.WebID, Name: "Vitae web", ExpiresAt: &session.ExpiresAt, Web: true}
	next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), identityContextKey{}, identity)))
}

func (s *Server) checkWebFiles() error {
	if file := s.config.SourceArchive; file != "" {
		info, err := os.Stat(file)
		if err != nil || !info.Mode().IsRegular() || !strings.EqualFold(filepath.Ext(file), ".zip") {
			return fmt.Errorf("invalid source archive")
		}
	}
	if dir := s.config.FlutterDir; dir != "" {
		for _, name := range []string{"index.html", "flutter_bootstrap.js", "main.dart.js"} {
			info, err := os.Stat(filepath.Join(dir, name))
			if err != nil || !info.Mode().IsRegular() {
				return fmt.Errorf("missing Flutter build file %s", name)
			}
		}
	}
	return nil
}

func (s *Server) sourceArchive(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="vitae-source.zip"`)
	http.ServeFile(w, r, s.config.SourceArchive)
}

func (s *Server) flutterAsset(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	switch name {
	case "", "index.html":
		session, valid := s.browserSession(r)
		if !valid || session.WebID == "" {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		name = "index.html"
	case "main.dart.js", "flutter.js", "flutter_bootstrap.js", "favicon.png", "manifest.json", "version.json":
	default:
		dir, _, _ := strings.Cut(name, "/")
		if dir != "assets" && dir != "canvaskit" && dir != "icons" {
			http.NotFound(w, r)
			return
		}
	}
	if !fs.ValidPath(name) || strings.ContainsAny(name, `:\`) || strings.Contains("/"+name, "/.") {
		http.NotFound(w, r)
		return
	}
	f, err := os.OpenInRoot(s.config.FlutterDir, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	// Only the Flutter document needs CanvasKit, worker and inline style permissions.
	if name == "index.html" {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; worker-src 'self' blob:; style-src 'self' 'unsafe-inline'; img-src 'self' blob: data:; font-src 'self' data:; connect-src 'self' blob:; frame-ancestors 'none'; object-src 'none'; base-uri 'self'; form-action 'self'")
		w.Header().Set("Referrer-Policy", "same-origin")
	}
	switch path.Ext(name) {
	case ".js", ".mjs":
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	case ".wasm":
		w.Header().Set("Content-Type", "application/wasm")
	case ".html":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
	}
	http.ServeContent(w, r, name, info.ModTime(), f)
}
