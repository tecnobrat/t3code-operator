package admin

import (
	"context"
	"embed"
	"encoding/base64"
	"html/template"
	"log/slog"
	"net/http"
	"os/exec"
	"strings"
	"time"

	qrcode "github.com/skip2/go-qrcode"

	"github.com/tecnobrat/t3code-operator/internal/gitconfig"
	"github.com/tecnobrat/t3code-operator/internal/ui"
)

const (
	cliTimeout     = 30 * time.Second
	maxDeviceLabel = 64
)

//go:embed templates/*.html
var templateFS embed.FS

var templates = template.Must(template.New("").Funcs(ui.Funcs()).Funcs(template.FuncMap{
	"timestamp": func(t time.Time) string { return t.UTC().Format("2006-01-02 15:04 UTC") },
}).ParseFS(templateFS, "templates/*.html"))

type Git interface {
	Settings(context.Context) (gitconfig.GitSettings, error)
}

type Server struct {
	OIDCURL    string
	Owner      string
	Hostname   string
	UserHeader string
	BasePath   string
	T3         T3
	Git        Git
	Log        *slog.Logger
}

func (s *Server) Handler() http.Handler {
	owned := http.NewServeMux()
	owned.HandleFunc("GET "+s.BasePath+"/{$}", s.index)
	owned.HandleFunc("POST "+s.BasePath+"/pair", s.pair)
	owned.HandleFunc("GET "+s.BasePath+"/pair/{id}", s.pairStatus)
	owned.HandleFunc("POST "+s.BasePath+"/sessions/{id}/revoke", s.revoke)

	mux := http.NewServeMux()
	mux.HandleFunc("GET "+s.BasePath+"/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.Handle(s.BasePath+"/", s.requireOwner(http.NewCrossOriginProtection().Handler(owned)))
	mux.Handle("GET "+s.BasePath, http.RedirectHandler(s.BasePath+"/", http.StatusMovedPermanently))
	return mux
}

func (s *Server) requireOwner(next http.Handler) http.Handler {
	if s.OIDCURL != "" {
		return s.oidc(next)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Header.Get(s.UserHeader) != s.Owner {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type page struct {
	BasePath string
	Hostname string
	Owner    string
}

type indexData struct {
	page
	ShowPairing    bool
	Sessions       []Session
	Git            gitconfig.GitSettings
	GitHubSignedIn bool
	GitError       bool
}

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), cliTimeout)
	defer cancel()
	sessions, err := s.T3.ListSessions(ctx)
	if err != nil {
		s.fail(w, "list sessions", err)
		return
	}
	data := indexData{
		page:        s.page(),
		Sessions:    sessions,
		ShowPairing: len(sessions) == 0 || r.URL.Query().Get("pair") == "new",
	}
	gitCtx, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	if data.Git, err = s.Git.Settings(gitCtx); err != nil {
		data.GitError = true
	} else if data.Git.Auth == gitconfig.GitAuthGH {
		data.GitHubSignedIn = exec.CommandContext(gitCtx, "gh", "auth", "status", "--active", "--hostname", "github.com").Run() == nil
	}
	s.render(w, http.StatusOK, "index.html", data)
}

type pairData struct {
	page
	Label     string
	Desktop   bool
	Remaining int64
	Pairing   Pairing
	QRCodeURI template.URL
}

func (s *Server) pair(w http.ResponseWriter, r *http.Request) {
	label := deviceLabel(r.PostFormValue("label"))
	if label == "" {
		s.render(w, http.StatusBadRequest, "onboarding.html", s.page())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), cliTimeout)
	defer cancel()
	p, err := s.T3.CreatePairing(ctx, label)
	if err != nil {
		s.fail(w, "create pairing link", err)
		return
	}
	png, err := qrcode.Encode(p.PairURL, qrcode.Medium, 320)
	if err != nil {
		s.fail(w, "render QR code", err)
		return
	}
	s.render(w, http.StatusOK, "pair.html", pairData{
		page:      s.page(),
		Label:     label,
		Desktop:   r.PostFormValue("action") == "desktop",
		Remaining: time.Until(p.ExpiresAt).Milliseconds(),
		Pairing:   p,
		// #nosec G203 -- the data URI is built from our own base64 PNG output.
		QRCodeURI: template.URL("data:image/png;base64," + base64.StdEncoding.EncodeToString(png)),
	})
}

// deviceLabel strips leading dashes so the label can never be parsed as a `t3 auth` flag.
func deviceLabel(raw string) string {
	label := strings.TrimLeft(strings.Join(strings.Fields(raw), " "), "- ")
	if runes := []rune(label); len(runes) > maxDeviceLabel {
		label = string(runes[:maxDeviceLabel])
	}
	return strings.TrimSpace(label)
}

func (s *Server) pairStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), cliTimeout)
	defer cancel()
	active, err := s.T3.PairingActive(ctx, r.PathValue("id"))
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if !active {
		w.WriteHeader(http.StatusGone)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) revoke(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), cliTimeout)
	defer cancel()
	if err := s.T3.RevokeSession(ctx, r.PathValue("id")); err != nil {
		s.fail(w, "revoke session", err)
		return
	}
	http.Redirect(w, r, s.BasePath+"/", http.StatusSeeOther)
}

func (s *Server) fail(w http.ResponseWriter, action string, err error) {
	s.Log.Error("admin action failed", "action", action, "error", err)
	s.render(w, http.StatusInternalServerError, "error.html", struct {
		page
		Action string
	}{s.page(), action})
}

func (s *Server) page() page {
	return page{BasePath: s.BasePath, Owner: s.Owner, Hostname: s.Hostname}
}

func (s *Server) render(w http.ResponseWriter, status int, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := templates.ExecuteTemplate(w, name, data); err != nil {
		s.Log.Error("render template", "template", name, "error", err)
	}
}
