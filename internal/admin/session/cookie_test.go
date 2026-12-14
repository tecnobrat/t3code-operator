package session

import (
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCookieIsolation(t *testing.T) {
	key := make([]byte, 32)
	rand.Read(key)
	if _, err := New(key[:16], "admin"); err == nil {
		t.Fatal("accepted short key")
	}
	cookies := func(scope string) *Cookies {
		t.Helper()
		c, err := New(key, scope)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	operator := cookies("operator")
	expires := time.Now().Add(time.Minute)
	grant := Grant{Host: "alice.example.org", User: "alice", Expires: expires}
	rec := httptest.NewRecorder()
	if err := operator.Set(rec, "session", "/", grant, expires); err != nil {
		t.Fatal(err)
	}
	res := rec.Result()
	defer res.Body.Close()
	req := httptest.NewRequest(http.MethodGet, "https://operator.example.org/", http.NoBody)
	cookie := res.Cookies()[0]
	var got Grant
	if operator.Read(req, "session", &got) {
		t.Fatal("accepted missing cookie")
	}
	req.Header.Set("Cookie", "session=invalid!")
	if operator.Read(req, "session", &got) {
		t.Fatal("accepted malformed cookie")
	}
	req.Header.Del("Cookie")
	req.AddCookie(cookie)
	if !cookies("operator").Read(req, "session", &got) || got.User != grant.User || got.Host != grant.Host || !got.Expires.Equal(expires) {
		t.Fatal("grant lost on restart")
	}
	if cookies("other").Read(req, "session", &got) {
		t.Error("accepted another scope")
	}
	req.Header.Add("Cookie", "login="+cookie.Value)
	if operator.Read(req, "login", &got) {
		t.Error("accepted a session as a login transaction")
	}
	rand.Read(key)
	if cookies("operator").Read(req, "session", &got) {
		t.Error("accepted a cookie encrypted with a retired key")
	}
	if err := operator.Set(rec, "session", "/", strings.Repeat("a", 4096), expires); err == nil {
		t.Error("accepted oversized cookie")
	}
}
