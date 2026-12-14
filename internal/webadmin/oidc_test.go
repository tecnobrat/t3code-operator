package webadmin

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"golang.org/x/oauth2"

	"github.com/tecnobrat/t3code-operator/internal/admin"
	"github.com/tecnobrat/t3code-operator/internal/admin/session"
)

func testProvider(t *testing.T) *httptest.Server {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, nil)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	provider := httptest.NewTLSServer(mux)
	t.Cleanup(provider.Close)
	issuer := provider.URL
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"issuer": issuer, "authorization_endpoint": issuer + "/authorize", "token_endpoint": issuer + "/token", "jwks_uri": issuer + "/keys"})
	})
	mux.HandleFunc("GET /keys", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey}}})
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		id, secret, ok := r.BasicAuth()
		parts := strings.Split(r.PostFormValue("code"), ".")
		if !ok || id != "t3" || secret != "secret" || len(parts) != 3 || oauth2.S256ChallengeFromVerifier(r.PostFormValue("code_verifier")) != parts[1] {
			http.Error(w, "invalid exchange", 400)
			return
		}
		claims := map[string]any{"sub": "123", "iss": issuer, "aud": "t3", "nonce": parts[0], "exp": time.Now().Add(time.Hour).Unix(), "user": "alice", "roles": []string{parts[2]}}
		switch parts[2] {
		case "bad-audience":
			claims["aud"] = "other"
		case "wrong-party":
			claims["azp"] = "other"
		case "missing-user":
			delete(claims, "user")
		case "invalid-groups":
			claims["roles"] = adminGroup
		case "unverified":
			claims["email"] = "alice@example.org"
			claims["email_verified"] = false
		case "verified":
			claims["email"] = "alice@example.org"
			claims["email_verified"] = true
			claims["exp"] = time.Now().Add(time.Minute).Unix()
		}
		token, err := jwt.Signed(signer).Claims(claims).Serialize()
		if err != nil {
			t.Error(err)
			http.Error(w, "signing failed", 500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"id_token": token, "access_token": "unused", "token_type": "Bearer"})
	})
	return provider
}

func oidcRequest(t *testing.T, h http.Handler, target string, status int, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, http.NoBody)
	req.Header.Set(userHeader, "mallory")
	req.Header.Set(groupsHeader, adminGroup)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != status {
		t.Fatalf("%s %s: got %d, want %d", req.Host, req.URL.Path, rec.Code, status)
	}
	return rec
}

func readCookie(t *testing.T, rec *httptest.ResponseRecorder, name string) *http.Cookie {
	t.Helper()
	res := rec.Result()
	defer res.Body.Close()
	for _, c := range res.Cookies() {
		if c.Name == name {
			if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Domain != "" {
				t.Fatalf("unsafe cookie %s", name)
			}
			return c
		}
	}
	t.Fatalf("no cookie %s", name)
	return nil
}

type ownerT3 struct{ admin.T3 }

func (ownerT3) PairingActive(context.Context, string) (bool, error) { return true, nil }

func TestAdminOIDC(t *testing.T) {
	provider := testProvider(t)
	mux := http.NewServeMux()
	operator := httptest.NewTLSServer(mux)
	t.Cleanup(operator.Close)
	// Allow the sidecar's back-channel request to trust the test operator certificate.
	old := http.DefaultTransport
	http.DefaultTransport = operator.Client().Transport
	t.Cleanup(func() { http.DefaultTransport = old })
	cfg := OIDCConfig{
		Issuer: provider.URL, ClientID: "t3", ClientSecret: "secret", UsernameClaim: "user", GroupsClaim: "roles",
		RedirectURL: operator.URL + "/oauth/callback", Duration: 15 * time.Minute,
		SessionKey: base64.StdEncoding.EncodeToString(make([]byte, 32)),
	}
	auth, err := NewOIDC(cfg, ".example.org", adminGroup)
	if err != nil {
		t.Fatal(err)
	}
	auth.client = provider.Client()
	server := &Server{Client: newClient(t, nil, newEnv("alice"), newEnv("bob")), AdminGroup: adminGroup, UserHeader: userHeader, GroupsHeader: groupsHeader, OIDC: auth}
	web := server.Handler()
	mux.Handle("/", web)
	owner := (&admin.Server{OIDCURL: operator.URL, Owner: "alice", Hostname: "alice.example.org", BasePath: "/_admin", T3: ownerT3{}}).Handler()
	const base = "https://alice.example.org/_admin/"
	oidcRequest(t, owner, base+"healthz", 200)
	oidcRequest(t, web, operator.URL+"/healthz", 200)
	oidcRequest(t, web, "https://wrong.example.org/", 400)
	oidcRequest(t, web, operator.URL+"/oauth/redeem", 405)
	oidcRequest(t, web, operator.URL+"/oauth/login?host="+strings.Repeat("a", 4096), 400)
	oidcRequest(t, owner, base+"pair/status", 401)
	begin := oidcRequest(t, owner, base+"?pair=new", 303)
	loginURL := begin.Header().Get("Location")
	start := oidcRequest(t, web, loginURL, 303)
	location, err := url.Parse(start.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	q := location.Query()
	if q.Get("redirect_uri") != cfg.RedirectURL || q.Get("state") == "" || q.Get("nonce") == "" || q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" {
		t.Fatal("incomplete OIDC authorization request")
	}
	txn := readCookie(t, start, loginCookie)
	callback := func(state, nonce, role string, status int) *httptest.ResponseRecorder {
		t.Helper()
		return oidcRequest(t, web, cfg.RedirectURL+"?state="+state+"&code="+nonce+"."+q.Get("code_challenge")+"."+role, status, txn)
	}
	state, nonce := q.Get("state"), q.Get("nonce")
	callback("wrong", nonce, adminGroup, 400)
	callback(state, "wrong", adminGroup, 401)
	callback(state, nonce, "bad-audience", 401)
	for _, role := range []string{"wrong-party", "missing-user", "invalid-groups"} {
		callback(state, nonce, role, 403)
	}
	oidcRequest(t, web, cfg.RedirectURL+"?state="+state+"&code=invalid", 401, txn)
	adminLogin := callback(state, nonce, adminGroup, 303)
	opCookie := readCookie(t, adminLogin, adminCookie)
	list := oidcRequest(t, web, operator.URL+"/", 200, opCookie)
	if strings.Contains(list.Body.String(), "mallory") {
		t.Error("trusted forged user header")
	}
	tampered := &http.Cookie{Name: adminCookie, Value: "bad" + opCookie.Value, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode}
	oidcRequest(t, web, operator.URL+"/", 303, tampered)
	accepted := callback(state, nonce, "users", 303)
	if accepted.Header().Get("Location") != loginURL {
		t.Fatal("login destination lost")
	}
	userCookie := readCookie(t, accepted, adminCookie)
	oidcRequest(t, web, operator.URL+"/", 403, userCookie)
	oidcRequest(t, web, strings.Replace(loginURL, "alice.", "bob.", 1), 403, userCookie)
	oidcRequest(t, web, strings.Replace(loginURL, "alice.example.org", "alice.invalid", 1), 400, userCookie)
	handoff := oidcRequest(t, web, loginURL, 303, userCookie)
	target := handoff.Header().Get("Location")
	if !strings.HasPrefix(target, base+"oauth/callback?code=") {
		t.Fatal("unexpected callback target")
	}
	oidcRequest(t, owner, target, 400)
	browser := readCookie(t, begin, "__Host-t3-owner-login")
	finish := oidcRequest(t, owner, target, 303, browser)
	if finish.Header().Get("Location") != "/_admin/?pair=new" {
		t.Fatal("pair request lost")
	}
	local := readCookie(t, finish, "t3-owner")
	if local.Path != "/_admin" || !local.Expires.Equal(userCookie.Expires) {
		t.Fatal("handoff changed session lifetime or scope")
	}
	oidcRequest(t, owner, base+"pair/status", 204, local)
	oidcRequest(t, owner, target, 403, browser)
	restarted, err := NewOIDC(cfg, ".example.org", adminGroup)
	if err != nil {
		t.Fatal(err)
	}
	afterRestart := &Server{Client: server.Client, AdminGroup: adminGroup, UserHeader: userHeader, OIDC: restarted}
	oidcRequest(t, afterRestart.Handler(), operator.URL+"/", 200, opCookie)

	past := time.Now().Add(-time.Minute)
	expired := httptest.NewRecorder()
	if err := auth.cookies.Set(expired, adminCookie, "/", identity{User: "alice", Admin: true, Expires: past}, past); err != nil {
		t.Fatal(err)
	}
	stale := readCookie(t, expired, adminCookie)
	renew := oidcRequest(t, web, operator.URL+"/", 303, stale)
	location, err = url.Parse(renew.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	q = location.Query()
	txn = readCookie(t, renew, loginCookie)
	if q.Get("state") == state || q.Get("nonce") == nonce {
		t.Fatal("renewal reused login transaction")
	}
	renewed := callback(q.Get("state"), q.Get("nonce"), "users", 303)
	oidcRequest(t, web, operator.URL+"/", 403, readCookie(t, renewed, adminCookie))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, operator.URL+"/new", http.NoBody)
	req.AddCookie(stale)
	web.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Fatalf("expired write returned %d", rec.Code)
	}
}

func TestHandoffBinding(t *testing.T) {
	var h handoffs
	grant := session.Grant{Host: "alice.test", User: "alice", Expires: time.Now().Add(time.Minute)}
	verifier := oauth2.GenerateVerifier()
	challenge := oauth2.S256ChallengeFromVerifier(verifier)
	for _, tc := range []struct {
		host, proof string
		expired     bool
	}{
		{"bob.test", verifier, false}, {grant.Host, oauth2.GenerateVerifier(), false}, {grant.Host, verifier, true},
	} {
		code := h.issue(grant, challenge)
		if tc.expired {
			ticket := h.pending[code]
			ticket.deadline = time.Now().Add(-time.Minute)
			h.pending[code] = ticket
		}
		values := url.Values{"code": {code}, "host": {tc.host}, "verifier": {tc.proof}}
		req := httptest.NewRequest(http.MethodPost, "/oauth/redeem", strings.NewReader(values.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		h.redeem(rec, req)
		if rec.Code != 403 {
			t.Errorf("invalid handoff accepted for %s", tc.host)
		}
	}
}

func testOIDCConfig() OIDCConfig {
	return OIDCConfig{
		Issuer: "https://login.example.org", ClientID: "t3", ClientSecret: "secret", UsernameClaim: "email", GroupsClaim: "roles",
		RedirectURL: "https://admin.example.org/oauth/callback", Duration: 15 * time.Minute,
		SessionKey: base64.StdEncoding.EncodeToString(make([]byte, 32)),
	}
}

func TestOIDCRejectsInvalidConfiguration(t *testing.T) {
	for _, tc := range []struct {
		setting string
		edit    func(*OIDCConfig)
	}{
		{"issuer", func(c *OIDCConfig) { c.Issuer = "http://login.example.org" }},
		{"callback", func(c *OIDCConfig) { c.RedirectURL += "?next=external" }},
		{"client", func(c *OIDCConfig) { c.ClientSecret = "" }},
		{"session key", func(c *OIDCConfig) { c.SessionKey = base64.StdEncoding.EncodeToString(make([]byte, 16)) }},
	} {
		cfg := testOIDCConfig()
		tc.edit(&cfg)
		if _, err := NewOIDC(cfg, ".example.org", adminGroup); err == nil {
			t.Errorf("accepted invalid %s", tc.setting)
		}
	}
}

func TestOIDCDiscoveryRejectsInsecureEndpointsAndRedirects(t *testing.T) {
	mux := http.NewServeMux()
	provider := httptest.NewTLSServer(mux)
	defer provider.Close()
	mux.HandleFunc("/insecure/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{
			"issuer":                 provider.URL + "/insecure",
			"authorization_endpoint": provider.URL + "/authorize",
			"token_endpoint":         strings.Replace(provider.URL, "https:", "http:", 1) + "/token",
			"jwks_uri":               provider.URL + "/keys",
		})
	})
	mux.HandleFunc("/redirect/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/unexpected", http.StatusFound)
	})
	mux.HandleFunc("/unexpected", func(http.ResponseWriter, *http.Request) { t.Error("followed discovery redirect") })
	for _, path := range []string{"/redirect", "/insecure"} {
		cfg := testOIDCConfig()
		cfg.Issuer = provider.URL + path
		auth, err := NewOIDC(cfg, ".example.org", adminGroup)
		if err != nil {
			t.Fatal(err)
		}
		auth.client.Transport = provider.Client().Transport
		web := (&Server{OIDC: auth, AdminGroup: adminGroup}).Handler()
		oidcRequest(t, web, auth.Origin()+"/", 503)
	}
}

func TestOIDCEmailVerificationAndTokenLifetime(t *testing.T) {
	provider := testProvider(t)
	cfg := testOIDCConfig()
	cfg.Issuer = provider.URL
	auth, err := NewOIDC(cfg, ".example.org", adminGroup)
	if err != nil {
		t.Fatal(err)
	}
	auth.client.Transport = provider.Client().Transport
	web := (&Server{OIDC: auth, AdminGroup: adminGroup}).Handler()
	for _, tc := range []struct {
		role   string
		status int
	}{{"unverified", 403}, {"verified", 303}} {
		begin := oidcRequest(t, web, auth.Origin()+"/", 303)
		dest, err := url.Parse(begin.Header().Get("Location"))
		if err != nil {
			t.Fatal(err)
		}
		q := dest.Query()
		code := q.Get("nonce") + "." + q.Get("code_challenge") + "." + tc.role
		result := oidcRequest(t, web, cfg.RedirectURL+"?state="+q.Get("state")+"&code="+code, tc.status, readCookie(t, begin, loginCookie))
		if tc.status == 303 && readCookie(t, result, adminCookie).Expires.After(time.Now().Add(time.Minute)) {
			t.Error("session extends beyond token lifetime")
		}
	}
}

func TestHandoffCapacityAndExpiry(t *testing.T) {
	h := handoffs{pending: map[string]handoff{}}
	now := time.Now()
	for i := range 4096 {
		h.pending[strconv.Itoa(i)] = handoff{deadline: now.Add(time.Minute)}
	}
	if h.issue(session.Grant{}, "challenge") != "" {
		t.Fatal("exceeded pending login limit")
	}
	h.pending["0"] = handoff{deadline: now.Add(-time.Minute)}
	if h.issue(session.Grant{}, "challenge") == "" {
		t.Fatal("expired login did not release capacity")
	}
	req := httptest.NewRequest(http.MethodPost, "/oauth/redeem", strings.NewReader("code="+strings.Repeat("a", 4096)))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.redeem(rec, req)
	if rec.Code != 400 {
		t.Errorf("oversized redemption returned %d", rec.Code)
	}
}
