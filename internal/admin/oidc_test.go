package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/tecnobrat/t3code-operator/internal/admin/session"
)

func TestOwnerRequiresCurrentGrantForThisHost(t *testing.T) {
	const host = "alice.example.org"
	const root = "https://" + host + "/_admin/"
	operator := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		grant := session.Grant{Host: host, User: "alice", Expires: time.Now().Add(time.Minute)}
		switch r.PostFormValue("code") {
		case "owner":
			grant.User = "bob"
		case "host":
			grant.Host = "bob.example.org"
		case "expired":
			grant.Expires = time.Now().Add(-time.Second)
		case "redirect":
			http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
			return
		case "valid":
		default:
			t.Error("unexpected redemption")
		}
		_ = json.NewEncoder(w).Encode(grant)
	}))
	defer operator.Close()
	old := http.DefaultTransport
	http.DefaultTransport = operator.Client().Transport
	defer func() { http.DefaultTransport = old }()
	server := &Server{OIDCURL: operator.URL, Hostname: host, BasePath: "/_admin", Owner: "alice", T3: paired(), Git: &fakeGit{}}
	h := server.Handler()
	request := func(handler http.Handler, target string, code int, cookies ...*http.Cookie) []*http.Cookie {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, target, http.NoBody)
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != code {
			t.Fatalf("%s returned %d, want %d", req.URL.Path, rec.Code, code)
		}
		res := rec.Result()
		defer res.Body.Close()
		return res.Cookies()
	}
	request(h, "https://bob.example.org/_admin/", 400)
	request(h, root+"pair/status", 401)
	request(h, root+"oauth/callback?code=valid", 400)
	browser := request(h, root+"?pair=new", 303)
	for _, code := range []string{"owner", "host", "expired", "redirect"} {
		request(h, root+"oauth/callback?code="+url.QueryEscape(code), 403, browser...)
	}
	cookies := request(h, root+"oauth/callback?code=valid", 303, browser...)
	request(h, root, 200, cookies...)
	request(server.Handler(), root, 303, cookies...)
	operator.Close()
	request(h, root+"oauth/callback?code=valid", 502, browser...)
}
