package admin

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tecnobrat/t3code-operator/internal/gitconfig"
)

const testUserHeader = "X-Auth-User"

type fakeT3 struct {
	pairing  Pairing
	label    string
	sessions []Session
	revoked  []string
	err      error
}

func (f *fakeT3) CreatePairing(_ context.Context, label string) (Pairing, error) {
	f.label = label
	return f.pairing, f.err
}

func paired() *fakeT3 { return &fakeT3{sessions: []Session{{ID: "sess-1"}}} }

func (f *fakeT3) ListSessions(context.Context) ([]Session, error) { return f.sessions, f.err }

func (f *fakeT3) RevokeSession(_ context.Context, id string) error {
	f.revoked = append(f.revoked, id)
	return f.err
}

type fakeGit struct {
	settings gitconfig.GitSettings

	err error
}

func (f *fakeGit) Settings(context.Context) (gitconfig.GitSettings, error) { return f.settings, f.err }

func newTestServer(t3 *fakeT3) http.Handler {
	return newTestServerWithGit(t3, &fakeGit{})
}

func newTestServerWithGit(t3 *fakeT3, git *fakeGit) http.Handler {
	s := &Server{Owner: "alice", UserHeader: testUserHeader, BasePath: "/_admin", T3: t3, Git: git, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	return s.Handler()
}

func do(h http.Handler, method, path, user string) *httptest.ResponseRecorder {
	return doForm(h, method, path, user, nil)
}

func doForm(h http.Handler, method, path, user string, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if user != "" {
		req.Header.Set(testUserHeader, user)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHealthzNeedsNoUser(t *testing.T) {
	if rec := do(newTestServer(&fakeT3{}), http.MethodGet, "/_admin/healthz", ""); rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
}

func TestRejectsOtherUsers(t *testing.T) {
	h := newTestServer(&fakeT3{})
	for _, tc := range []struct{ method, path, user string }{
		{http.MethodGet, "/_admin/", ""},
		{http.MethodGet, "/_admin/", "mallory"},
		{http.MethodPost, "/_admin/pair", "mallory"},
		{http.MethodPost, "/_admin/sessions/abc/revoke", ""},
		{http.MethodPost, "/_admin/git/identity", "mallory"},
		{http.MethodPost, "/_admin/git/auth", "mallory"},
		{http.MethodPost, "/_admin/git/ssh-key", "mallory"},
	} {
		if rec := do(h, tc.method, tc.path, tc.user); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s as %q: status = %d, want 403", tc.method, tc.path, tc.user, rec.Code)
		}
	}
}

func TestRejectsCrossOriginPosts(t *testing.T) {
	t3 := paired()
	h := newTestServer(t3)
	for _, site := range []string{"cross-site", "same-site"} {
		req := httptest.NewRequest(http.MethodPost, "/_admin/pair", strings.NewReader("label=Mallory"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set(testUserHeader, "alice")
		req.Header.Set("Sec-Fetch-Site", site)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s POST: status = %d, want 403", site, rec.Code)
		}
	}
	if t3.label != "" {
		t.Errorf("label changed to %q by a cross-origin request", t3.label)
	}
}

func TestBarePathRedirects(t *testing.T) {
	rec := do(newTestServer(&fakeT3{}), http.MethodGet, "/_admin", "alice")
	if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/_admin/" {
		t.Errorf("status = %d location = %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestIndexListsSessions(t *testing.T) {
	last := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	t3 := &fakeT3{sessions: []Session{{
		ID:              "sess-1",
		Method:          "browser-session-cookie",
		Client:          ClientInfo{Browser: "Firefox", OS: "Linux"},
		ExpiresAt:       time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
		LastConnectedAt: &last,
	}}}
	rec := do(newTestServer(t3), http.MethodGet, "/_admin/", "alice")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"Firefox", "<span>Linux</span>", "Seen 2026-10-01 12:00 UTC", "Expires 2026-11-01 00:00 UTC", `<span class="owner-name">alice</span>`, "<h1", `action="/_admin/sessions/sess-1/revoke"`, `action="/_admin/pair"`} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q", want)
		}
	}
}

func TestPairRendersLinkAndQRCode(t *testing.T) {
	t3 := &fakeT3{pairing: Pairing{
		PairURL:   "https://alice-t3.example.dev/pair#token=ABC123",
		ExpiresAt: time.Date(2026, 10, 2, 12, 5, 0, 0, time.UTC),
	}}
	rec := do(newTestServer(t3), http.MethodPost, "/_admin/pair", "alice")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
	}
	body := rec.Body.String()
	for _, want := range []string{`value="https://alice-t3.example.dev/pair#token=ABC123"`, `src="data:image/png;base64,`, "2026-10-02 12:05 UTC"} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q", want)
		}
	}
}

func TestIndexOnboardsWhenNoDevicesArePaired(t *testing.T) {
	rec := do(newTestServer(&fakeT3{}), http.MethodGet, "/_admin/", "alice")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"Welcome to T3 Code, alice", `name="label"`, `action="/_admin/pair"`, `href="/_admin/?setup=skip"`} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q", want)
		}
	}
	if strings.Contains(body, `id="git"`) {
		t.Error("settings shown during onboarding")
	}
}

func TestIndexSkipsOnboarding(t *testing.T) {
	h := newTestServer(&fakeT3{})
	rec := do(h, http.MethodGet, "/_admin/?setup=skip", "alice")
	body := rec.Body.String()
	for _, want := range []string{`class="sidenav"`, "No devices are paired yet", `id="git"`} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q", want)
		}
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Path != "/_admin/" || !cookies[0].HttpOnly {
		t.Fatalf("cookies = %+v, want one HttpOnly skip cookie on /_admin/", cookies)
	}

	req := httptest.NewRequest(http.MethodGet, "/_admin/", nil)
	req.Header.Set(testUserHeader, "alice")
	req.AddCookie(cookies[0])
	next := httptest.NewRecorder()
	h.ServeHTTP(next, req)
	if strings.Contains(next.Body.String(), "Welcome to T3 Code") {
		t.Error("onboarding shown again after skipping")
	}
}

func TestPairLabelsTheDevice(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"", "admin"},
		{"   ", "admin"},
		{"  Work   laptop ", "Work laptop"},
		{"--base-dir /tmp", "base-dir /tmp"},
		{"- -", "admin"},
		{strings.Repeat("é", 70), strings.Repeat("é", 64)},
	} {
		t3 := &fakeT3{pairing: Pairing{PairURL: "https://alice-t3.example.dev/pair#token=ABC123"}}
		doForm(newTestServer(t3), http.MethodPost, "/_admin/pair", "alice", url.Values{"label": {tc.in}})
		if t3.label != tc.want {
			t.Errorf("label %q: got %q, want %q", tc.in, t3.label, tc.want)
		}
	}
}

func TestRevokeRedirectsToIndex(t *testing.T) {
	t3 := &fakeT3{}
	rec := do(newTestServer(t3), http.MethodPost, "/_admin/sessions/sess-1/revoke", "alice")
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/_admin/" {
		t.Errorf("status = %d location = %q", rec.Code, rec.Header().Get("Location"))
	}
	if len(t3.revoked) != 1 || t3.revoked[0] != "sess-1" {
		t.Errorf("revoked = %v", t3.revoked)
	}
}

func TestCLIErrorsRenderServerError(t *testing.T) {
	h := newTestServer(&fakeT3{err: errors.New("boom")})
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/_admin/"},
		{http.MethodPost, "/_admin/pair"},
		{http.MethodPost, "/_admin/sessions/x/revoke"},
	} {
		rec := do(h, tc.method, tc.path, "alice")
		if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "Could not") {
			t.Errorf("%s %s: status = %d", tc.method, tc.path, rec.Code)
		}
	}
}

func TestPairQRCodeFailureRendersServerError(t *testing.T) {
	t3 := &fakeT3{pairing: Pairing{PairURL: strings.Repeat("x", 8000)}}
	if rec := do(newTestServer(t3), http.MethodPost, "/_admin/pair", "alice"); rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500 when the link cannot be QR encoded", rec.Code)
	}
}

func TestGitReadOnly(t *testing.T) {
	for _, tc := range []struct {
		auth gitconfig.GitAuth
		want string
	}{
		{gitconfig.GitAuthSSH, "ssh-ed25519 AAAA"},
		{gitconfig.GitAuthGenerateSSH, "chmod 600"},
		{gitconfig.GitAuthNone, "Manage Git authentication"},
		{gitconfig.GitAuthToken, "token supplied"},
	} {
		git := &fakeGit{settings: gitconfig.GitSettings{Name: "Alice", Email: "alice@example.dev", Auth: tc.auth, PublicKey: "ssh-ed25519 AAAA", KeyInsecure: true}}
		h := newTestServerWithGit(paired(), git)
		body := do(h, http.MethodGet, "/_admin/", "alice").Body.String()
		for _, want := range []string{"Alice", "alice@example.dev", tc.want} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: missing %q", tc.auth, want)
			}
		}
		if strings.Contains(body, "/_admin/git/") {
			t.Error("git forms still present")
		}
		for _, path := range []string{"identity", "auth", "ssh-key"} {
			if rec := do(h, http.MethodPost, "/_admin/git/"+path, "alice"); rec.Code != http.StatusNotFound {
				t.Errorf("POST %s: %d", path, rec.Code)
			}
		}
	}
}

func TestGitHubLogin(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	git := &fakeGit{settings: gitconfig.GitSettings{Auth: gitconfig.GitAuthGH, GitHubURL: "ssh://git@github.com/owner/repo.git"}}
	h := newTestServerWithGit(paired(), git)
	for code, want := range map[string]string{"0": "Signed in to GitHub", "1": "gh auth login"} {
		if err := os.WriteFile(filepath.Join(dir, "gh"), []byte("#!/bin/sh\necho hidden-output\nexit "+code+"\n"), 0o700); err != nil { //nolint:gosec // executable test stub
			t.Fatal(err)
		}
		body := do(h, http.MethodGet, "/_admin/", "alice").Body.String()
		if !strings.Contains(body, want) || !strings.Contains(body, "redirects GitHub") || strings.Contains(body, "hidden-output") {
			t.Errorf("status %s: %s", code, body)
		}
	}
}

func TestIndexSurvivesGitErrors(t *testing.T) {
	t3 := &fakeT3{sessions: []Session{{ID: "sess-1"}}}
	rec := do(newTestServerWithGit(t3, &fakeGit{err: errors.New("bad config")}), http.MethodGet, "/_admin/", "alice")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"Could not read the git settings", `action="/_admin/sessions/sess-1/revoke"`} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q", want)
		}
	}
	if strings.Contains(body, `action="/_admin/git/identity"`) {
		t.Error("git forms shown despite the read error")
	}
}
