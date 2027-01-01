package api

import (
	_ "embed"
	"html/template"
	"mime"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

const knownCookie = "dossier_browser"

//go:embed standalone.html
var browserHTML string

var browserTemplate = template.Must(template.New("browser").Parse(browserHTML))
var pairingID = regexp.MustCompile(`^pair_[a-f0-9]{32}$`)
var desktopAgent = regexp.MustCompile(`\bDossierDesktop/\S+`)

func (s *Server) standaloneRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /login", s.browserPage)
	mux.HandleFunc("GET /pair", s.browserPage)
	mux.HandleFunc("POST /login", s.browserPost)
	mux.HandleFunc("POST /pair", s.browserPost)
	mux.HandleFunc("POST /logout", s.browserPost)
	mux.HandleFunc("GET /api/session", s.browserSessionProbe)
	if s.config.SourceArchive != "" {
		mux.HandleFunc("GET /vitae-source.zip", s.sourceArchive)
		mux.HandleFunc("GET /vitae-license.txt", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = w.Write(s.sourceLicense)
		})
	}
	if s.config.FlutterDir != "" {
		mux.HandleFunc("GET /api/browser/v1/session", s.browserBootstrap)
		mux.HandleFunc("POST /api/browser/v1/notification-test", s.browserNotificationTest)
		mux.HandleFunc("GET /api/browser/v1/notification-channels", s.browserNotificationChannels)
		mux.HandleFunc("POST /api/browser/v1/notification-channels", s.browserNotificationChannels)
		mux.HandleFunc("GET /api/browser/v1/notification-log", s.browserNotificationLog)
		mux.HandleFunc("POST /api/browser/v1/webhook-key", s.browserWebhookKey(false))
		mux.HandleFunc("POST /api/browser/v1/webhook-key/rotate", s.browserWebhookKey(true))
		mux.HandleFunc("GET /api/browser/v1/notification-preferences", s.browserNotificationPreferences)
		mux.HandleFunc("POST /api/browser/v1/notification-preferences", s.browserNotificationPreferences)
		mux.HandleFunc("GET /api/browser/v1/writing-guidance", s.browserWritingGuidance)
		mux.HandleFunc("POST /api/browser/v1/writing-guidance", s.browserWritingGuidance)
		mux.HandleFunc("GET /api/browser/v1/writing-settings", s.browserWritingSettings)
		mux.HandleFunc("POST /api/browser/v1/writing-settings", s.browserWritingSettings)
		mux.HandleFunc("GET /api/browser/v1/tokens", s.browserTokens)
		mux.HandleFunc("DELETE /api/browser/v1/tokens/{id}", s.browserTokens)
		mux.HandleFunc("GET /", s.flutterAsset)
	} else {
		mux.HandleFunc("GET /{$}", s.browserPage)
	}
}

func (s *Server) browserSession(r *http.Request) (auth.Session, bool) {
	cookie, err := r.Cookie(auth.SessionCookieName())
	if err != nil {
		return auth.Session{}, false
	}
	now := s.now().UTC()
	session, valid := s.auth.DecodeSession(cookie.Value, now)
	if !valid || session.WebID == "" {
		return session, valid
	}
	active, err := s.store.WebSessionActive(r.Context(), session.WebID, now)
	return session, err == nil && active
}

func browserCookie(w http.ResponseWriter, name, value string, age int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: age})
}

func (s *Server) renderBrowser(w http.ResponseWriter, status int, id string, signedIn, approved bool, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
	w.WriteHeader(status)
	_ = browserTemplate.Execute(w, struct {
		ID, Message                         string
		SignedIn, Approved, Flutter, Source bool
	}{id, message, signedIn, approved, s.config.FlutterDir != "", s.config.SourceArchive != ""})
}

func (s *Server) browserPage(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id != "" && !pairingID.MatchString(id) {
		http.Error(w, "Invalid pairing link.", 400)
		return
	}
	session, valid := s.browserSession(r)
	// An old web cookie can still approve a phone. Flutter requires a
	// revocable Go scope, created by a fresh sign-in.
	if id == "" && s.config.FlutterDir != "" && session.WebID == "" {
		valid = false
	}
	s.renderBrowser(w, 200, id, valid, false, "")
}

func (s *Server) browserPost(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r, s.config.TrustProxy) {
		http.Error(w, "Use this server’s sign-in page.", 403)
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err != nil || media != "application/x-www-form-urlencoded" || r.URL.RawQuery != "" || r.ParseForm() != nil {
		http.Error(w, "Invalid form.", 400)
		return
	}
	for key, values := range r.PostForm {
		allowed := r.URL.Path == "/login" && (key == "password" || key == "remember" || key == "id") ||
			r.URL.Path == "/pair" && (key == "id" || key == "code")
		if !allowed || len(values) != 1 {
			http.Error(w, "Invalid form.", 400)
			return
		}
	}
	id := r.PostForm.Get("id")
	if (id != "" || r.URL.Path == "/pair") && !pairingID.MatchString(id) {
		http.Error(w, "Invalid pairing link.", 400)
		return
	}
	if r.URL.Path == "/login" {
		s.login(w, r, id)
		return
	}
	session, valid := s.browserSession(r)
	if r.URL.Path == "/logout" {
		if valid && session.WebID != "" {
			if err := s.store.EndWebSession(r.Context(), session.WebID); err != nil {
				http.Error(w, "Sign out failed. Try again.", 503)
				return
			}
		}
		browserCookie(w, auth.SessionCookieName(), "", -1)
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if !valid {
		s.renderBrowser(w, 401, id, false, false, "Sign in to approve this device.")
		return
	}
	if !s.allowApproval(r, id) {
		w.Header().Set("Retry-After", "60")
		s.renderBrowser(w, 429, id, true, false, "Wait a minute before trying again.")
		return
	}
	code := r.PostForm.Get("code")
	if pairingCodePattern.MatchString(code) {
		if _, err := s.store.ApprovePairing(r.Context(), id, auth.HashToken(code), s.now().UTC()); err == nil {
			s.renderBrowser(w, 200, id, true, true, "")
			return
		}
	}
	s.renderBrowser(w, 400, id, true, false, "Check the six digits or start a new pairing if the code expired.")
}

func (s *Server) login(w http.ResponseWriter, r *http.Request, id string) {
	password := r.PostForm.Get("password")
	if password == "" || (r.PostForm.Has("remember") && r.PostForm.Get("remember") != "on") {
		s.renderBrowser(w, 400, id, false, false, "Enter your password.")
		return
	}
	busy := func() { s.renderBrowser(w, 503, id, false, false, "Sign-in is unavailable. Please try again.") }
	select {
	case s.loginSlots <- struct{}{}:
		defer func() { <-s.loginSlots }()
	default:
		w.Header().Set("Retry-After", "1")
		busy()
		return
	}
	now := s.now().UTC()
	var known string
	if c, err := r.Cookie(knownCookie); err == nil {
		known = s.auth.KnownBrowser(c.Value, now)
	}
	wait, success, err := s.store.BeginLogin(r.Context(), clientIP(s.config.TrustProxy, r), known, now)
	if err != nil {
		busy()
		return
	}
	if wait > 0 {
		seconds := strconv.Itoa(int((wait + time.Second - 1) / time.Second))
		w.Header().Set("Retry-After", seconds)
		s.renderBrowser(w, 429, id, false, false, "Too many attempts. Try again in "+seconds+" seconds.")
		return
	}
	if !s.verifyPassword(password) {
		s.renderBrowser(w, 401, id, false, false, "Incorrect password. Try again.")
		return
	}
	if err := success(); err != nil {
		busy()
		return
	}
	persistent := r.PostForm.Get("remember") == "on" || desktopAgent.MatchString(r.UserAgent())
	lifetime, age := 24*time.Hour, 0
	if persistent {
		lifetime = 30 * 24 * time.Hour
		age = int(lifetime / time.Second)
	}
	browserID, err := randomid.New("")
	if err != nil {
		busy()
		return
	}
	browser, err := s.auth.EncodeBrowser(browserID, now)
	if err != nil {
		busy()
		return
	}
	scope, err := randomid.New("web_")
	if err != nil {
		busy()
		return
	}
	session, err := s.auth.EncodeWebSession(scope, persistent, now, lifetime)
	if err != nil {
		busy()
		return
	}
	if err := s.store.StartWebSession(r.Context(), scope, now, now.Truncate(time.Second).Add(lifetime)); err != nil {
		busy()
		return
	}
	browserCookie(w, auth.SessionCookieName(), session, age)
	browserCookie(w, knownCookie, browser, int(auth.KnownBrowserLifetime/time.Second))
	target := "/"
	if id != "" {
		target = "/pair?id=" + id
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}
