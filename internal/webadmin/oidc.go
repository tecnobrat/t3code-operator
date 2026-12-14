package webadmin

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/tecnobrat/t3code-operator/internal/admin/session"
)

const (
	loginCookie = "__Host-t3-login"
	adminCookie = "__Host-t3-admin"
)

type OIDCConfig struct {
	Issuer, ClientID, ClientSecret, RedirectURL string
	UsernameClaim, GroupsClaim, SessionKey      string
	Duration                                    time.Duration
	Scopes                                      []string
}

type OIDC struct {
	config    OIDCConfig
	origin    string
	suffix    string
	cookies   *session.Cookies
	client    *http.Client
	discovery sync.Mutex
	provider  *oidc.Provider
	handoffs  handoffs
}

func secureURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && !strings.ContainsAny(raw, "?#\\")
}

func NewOIDC(cfg OIDCConfig, suffix, group string) (*OIDC, error) {
	if !secureURL(cfg.Issuer) {
		return nil, errors.New("--oidc-issuer must be an HTTPS issuer URL")
	}
	redirect, err := url.Parse(cfg.RedirectURL)
	if err != nil || !secureURL(cfg.RedirectURL) || redirect.EscapedPath() != "/oauth/callback" {
		return nil, errors.New("--oidc-redirect-url must be https://<operator host>/oauth/callback")
	}
	if cfg.ClientID == "" || cfg.ClientSecret == "" || cfg.UsernameClaim == "" || cfg.GroupsClaim == "" || cfg.Duration < time.Second {
		return nil, errors.New("OIDC requires --oidc-client-id, OIDC_CLIENT_SECRET, username and groups claims and --session-duration of at least 1s")
	}
	key, err := base64.StdEncoding.DecodeString(cfg.SessionKey)
	if err != nil || len(key) != 32 {
		return nil, errors.New("SESSION_KEY must be 32 bytes encoded with standard base64")
	}
	cfg.SessionKey = ""
	scope := strings.Join([]string{cfg.Issuer, cfg.ClientID, cfg.RedirectURL, cfg.UsernameClaim, cfg.GroupsClaim, group, cfg.Duration.String()}, "\x00")
	cookies, err := session.New(key, scope)
	if err != nil {
		return nil, err
	}
	return &OIDC{
		config: cfg, origin: "https://" + redirect.Host, suffix: suffix, cookies: cookies,
		client: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}, nil
}

func (o *OIDC) Origin() string { return o.origin }

// Discover on demand so provider downtime cannot prevent Kubernetes reconciliation.
func (o *OIDC) discover(ctx context.Context) (*oidc.Provider, error) {
	o.discovery.Lock()
	defer o.discovery.Unlock()
	if o.provider == nil {
		p, err := oidc.NewProvider(ctx, o.config.Issuer)
		if err != nil {
			return nil, err
		}
		var metadata struct {
			Keys string `json:"jwks_uri"`
		}
		if p.Claims(&metadata) != nil || !secureURL(metadata.Keys) || !secureURL(p.Endpoint().AuthURL) || !secureURL(p.Endpoint().TokenURL) {
			return nil, errors.New("invalid provider endpoints")
		}
		o.provider = p
	}
	return o.provider, nil
}

type identity struct {
	User    string
	Admin   bool
	Expires time.Time
}

type transaction struct {
	State, Nonce, Verifier, Path string
	Expires                      time.Time
}

func (o *OIDC) handler(s *Server, protected http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if !strings.EqualFold("https://"+r.Host, o.origin) {
			http.Error(w, "unexpected host", http.StatusBadRequest)
			return
		}
		if r.URL.Path == "/oauth/redeem" {
			o.handoffs.redeem(w, r)
			return
		}
		var id identity
		if r.URL.Path == "/oauth/callback" || !o.cookies.Read(r, adminCookie, &id) || !time.Now().Before(id.Expires) {
			o.authenticate(w, r, s.AdminGroup)
			return
		}
		if r.URL.Path == "/oauth/login" && r.Method == http.MethodGet {
			o.authorizeOwner(w, r, s.Client, id)
			return
		}
		if !id.Admin {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		r.Header.Set(s.UserHeader, id.User)
		protected.ServeHTTP(w, r)
	})
}

func (o *OIDC) authenticate(w http.ResponseWriter, r *http.Request, group string) {
	if r.Method != http.MethodGet {
		http.Error(w, "Session expired. Reload the admin page to sign in.", http.StatusUnauthorized)
		return
	}
	ctx := oidc.ClientContext(r.Context(), o.client)
	provider, err := o.discover(ctx)
	if err != nil {
		http.Error(w, "identity provider unavailable", http.StatusServiceUnavailable)
		return
	}
	cfg := oauth2.Config{
		ClientID: o.config.ClientID, ClientSecret: o.config.ClientSecret, RedirectURL: o.config.RedirectURL,
		Endpoint: provider.Endpoint(), Scopes: append([]string{oidc.ScopeOpenID}, o.config.Scopes...),
	}
	if r.URL.Path != "/oauth/callback" {
		flow := transaction{State: rand.Text(), Nonce: rand.Text(), Verifier: oauth2.GenerateVerifier(), Path: r.URL.EscapedPath(), Expires: time.Now().Add(5 * time.Minute)}
		if r.URL.Path == "/oauth/login" {
			flow.Path += "?" + r.URL.Query().Encode()
		}
		if !strings.HasPrefix(flow.Path, "/") || o.cookies.Set(w, loginCookie, "/", flow, flow.Expires) != nil {
			http.Error(w, "invalid login request", http.StatusBadRequest)
			return
		}
		http.Redirect(w, r, cfg.AuthCodeURL(flow.State, oidc.Nonce(flow.Nonce), oauth2.S256ChallengeOption(flow.Verifier)), http.StatusSeeOther)
		return
	}
	var flow transaction
	query := r.URL.Query()
	if !o.cookies.Read(r, loginCookie, &flow) || !time.Now().Before(flow.Expires) || flow.State != query.Get("state") || query.Get("code") == "" || query.Has("error") {
		http.Error(w, "invalid login", http.StatusBadRequest)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: loginCookie, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode, MaxAge: -1})
	token, err := cfg.Exchange(ctx, query.Get("code"), oauth2.VerifierOption(flow.Verifier))
	if err != nil {
		http.Error(w, "login failed", http.StatusUnauthorized)
		return
	}
	raw, _ := token.Extra("id_token").(string)
	verified, err := provider.Verifier(&oidc.Config{ClientID: cfg.ClientID}).Verify(ctx, raw)
	if err != nil || verified.Nonce != flow.Nonce || verified.Subject == "" {
		http.Error(w, "invalid identity", http.StatusUnauthorized)
		return
	}
	id, err := o.identity(verified, group)
	if err != nil {
		http.Error(w, "invalid identity claims", http.StatusForbidden)
		return
	}
	if err := o.cookies.Set(w, adminCookie, "/", id, id.Expires); err != nil {
		http.Error(w, "cannot establish session", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, o.origin+flow.Path, http.StatusSeeOther)
}

func (o *OIDC) identity(token *oidc.IDToken, group string) (identity, error) {
	var claims map[string]json.RawMessage
	if err := token.Claims(&claims); err != nil {
		return identity{}, err
	}
	var user, azp string
	if json.Unmarshal(claims[o.config.UsernameClaim], &user) != nil || strings.TrimSpace(user) == "" {
		return identity{}, fmt.Errorf("missing %s", o.config.UsernameClaim)
	}
	if raw, ok := claims["azp"]; ok || len(token.Audience) > 1 {
		if json.Unmarshal(raw, &azp) != nil || azp != o.config.ClientID {
			return identity{}, errors.New("unexpected authorized party")
		}
	}
	if o.config.UsernameClaim == "email" && string(claims["email_verified"]) != "true" {
		return identity{}, errors.New("unverified email")
	}
	var groups []string
	if raw, ok := claims[o.config.GroupsClaim]; ok {
		if err := json.Unmarshal(raw, &groups); err != nil {
			return identity{}, err
		}
	}
	expires := time.Now().Add(o.config.Duration)
	if token.Expiry.Before(expires) {
		expires = token.Expiry
	}
	return identity{User: user, Admin: slices.Contains(groups, group), Expires: expires}, nil
}
