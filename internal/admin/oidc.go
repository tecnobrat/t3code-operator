package admin

import (
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/oauth2"

	"github.com/tecnobrat/t3code-operator/internal/admin/session"
)

const (
	ownerCookie = "t3-owner"
	loginCookie = "__Host-t3-owner-login"
)

type login struct {
	Verifier string
	Pair     bool
	Expires  time.Time
}

func (s *Server) oidc(next http.Handler) http.Handler {
	// Each pod has its own key. After a restart the operator can repeat the handoff.
	key := make([]byte, 32)
	rand.Read(key)
	cookies, err := session.New(key, s.Hostname)
	if err != nil {
		panic(err)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if !strings.EqualFold(r.Host, s.Hostname) {
			http.Error(w, "unexpected host", http.StatusBadRequest)
			return
		}
		if r.URL.Path == s.BasePath+"/oauth/callback" {
			s.finishLogin(w, r, cookies)
			return
		}
		var grant session.Grant
		if cookies.Read(r, ownerCookie, &grant) && grant.User == s.Owner && grant.Host == s.Hostname && time.Now().Before(grant.Expires) {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodGet || r.URL.Path != s.BasePath+"/" {
			http.Error(w, "Session expired. Reload the admin page to sign in.", http.StatusUnauthorized)
			return
		}
		flow := login{Verifier: oauth2.GenerateVerifier(), Pair: r.URL.Query().Get("pair") == "new", Expires: time.Now().Add(5 * time.Minute)}
		if err := cookies.Set(w, loginCookie, "/", flow, flow.Expires); err != nil {
			http.Error(w, "cannot start login", http.StatusInternalServerError)
			return
		}
		params := url.Values{"host": {s.Hostname}, "challenge": {oauth2.S256ChallengeFromVerifier(flow.Verifier)}}
		http.Redirect(w, r, s.OIDCURL+"/oauth/login?"+params.Encode(), http.StatusSeeOther)
	})
}

func (s *Server) finishLogin(w http.ResponseWriter, r *http.Request, cookies *session.Cookies) {
	var flow login
	code := r.URL.Query().Get("code")
	if r.Method != http.MethodGet || code == "" || !cookies.Read(r, loginCookie, &flow) || !time.Now().Before(flow.Expires) {
		http.Error(w, "invalid login", http.StatusBadRequest)
		return
	}
	form := url.Values{"code": {code}, "verifier": {flow.Verifier}, "host": {s.Hostname}}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, s.OIDCURL+"/oauth/redeem", strings.NewReader(form.Encode()))
	if err != nil {
		http.Error(w, "invalid login endpoint", http.StatusInternalServerError)
		return
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	client := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		http.Error(w, "login unavailable", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	var grant session.Grant
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(&grant) != nil ||
		grant.Host != s.Hostname || grant.User != s.Owner || !time.Now().Before(grant.Expires) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: loginCookie, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode, MaxAge: -1})
	if err := cookies.Set(w, ownerCookie, s.BasePath, grant, grant.Expires); err != nil {
		http.Error(w, "cannot establish session", http.StatusInternalServerError)
		return
	}
	target := s.BasePath + "/"
	if flow.Pair {
		target += "?pair=new"
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}
