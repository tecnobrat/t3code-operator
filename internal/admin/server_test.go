package admin

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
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
	settings  GitSettings
	generated int
	err       error
}

func (f *fakeGit) Settings(context.Context) (GitSettings, error) { return f.settings, f.err }

func (f *fakeGit) SetIdentity(_ context.Context, name, email string) error {
	f.settings.Name, f.settings.Email = name, email
	return f.err
}

func (f *fakeGit) SetAuth(_ context.Context, auth GitAuth) error {
	f.settings.Auth = auth
	return f.err
}

func (f *fakeGit) GenerateSSHKey(context.Context) error {
	f.generated++
	return f.err
}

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
	git := &fakeGit{}
	h := newTestServerWithGit(paired(), git)
	for _, site := range []string{"cross-site", "same-site"} {
		req := httptest.NewRequest(http.MethodPost, "/_admin/git/identity", strings.NewReader("name=Mallory"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set(testUserHeader, "alice")
		req.Header.Set("Sec-Fetch-Site", site)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s POST: status = %d, want 403", site, rec.Code)
		}
	}
	if git.settings.Name != "" {
		t.Errorf("identity changed to %q by a cross-origin request", git.settings.Name)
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
	if strings.Contains(body, `action="/_admin/git/identity"`) {
		t.Error("settings shown during onboarding")
	}
}

func TestIndexSkipsOnboarding(t *testing.T) {
	h := newTestServer(&fakeT3{})
	rec := do(h, http.MethodGet, "/_admin/?setup=skip", "alice")
	body := rec.Body.String()
	for _, want := range []string{`class="sidenav"`, "No devices are paired yet", `action="/_admin/git/identity"`} {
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

func TestIndexShowsGitSettings(t *testing.T) {
	git := &fakeGit{settings: GitSettings{Name: "Alice", Email: "alice@example.dev", Auth: GitAuthSSH, PublicKey: "ssh-ed25519 AAAA alice@t3"}}
	rec := do(newTestServerWithGit(paired(), git), http.MethodGet, "/_admin/", "alice")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{`value="Alice"`, `value="alice@example.dev"`, `value="ssh" checked`, `value="ssh-ed25519 AAAA alice@t3"`} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q", want)
		}
	}
	if strings.Contains(body, `action="/_admin/git/ssh-key"`) {
		t.Error("generate button shown although a key exists")
	}
}

func TestIndexWarnsWhenUserConfigOverridesAuth(t *testing.T) {
	git := &fakeGit{settings: GitSettings{Auth: GitAuthHTTPS, GitHubURL: "ssh://git@github.com/owner/repo.git"}}
	body := do(newTestServerWithGit(paired(), git), http.MethodGet, "/_admin/", "alice").Body.String()
	if !strings.Contains(body, "overrides this") || !strings.Contains(body, "ssh://git@github.com/owner/repo.git") {
		t.Error("override warning missing")
	}
}

func TestIndexWarnsAboutInsecureKey(t *testing.T) {
	git := &fakeGit{settings: GitSettings{PublicKey: "ssh-ed25519 AAAA", KeyInsecure: true}}
	if body := do(newTestServerWithGit(paired(), git), http.MethodGet, "/_admin/", "alice").Body.String(); !strings.Contains(body, "chmod 600") {
		t.Error("insecure key warning missing")
	}
}

func TestIndexOffersKeyGenerationAndGhHint(t *testing.T) {
	git := &fakeGit{settings: GitSettings{Auth: GitAuthHTTPS}}
	body := do(newTestServerWithGit(paired(), git), http.MethodGet, "/_admin/", "alice").Body.String()
	for _, want := range []string{`action="/_admin/git/ssh-key"`, "gh auth login", `value="https" checked`} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q", want)
		}
	}
}

func TestGitFormsSaveAndRedirect(t *testing.T) {
	git := &fakeGit{}
	h := newTestServerWithGit(&fakeT3{}, git)
	for _, tc := range []struct {
		path string
		form url.Values
	}{
		{"/_admin/git/identity", url.Values{"name": {"Alice"}, "email": {"alice@example.dev"}}},
		{"/_admin/git/auth", url.Values{"auth": {"https"}}},
		{"/_admin/git/ssh-key", nil},
	} {
		rec := doForm(h, http.MethodPost, tc.path, "alice", tc.form)
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/_admin/" {
			t.Errorf("%s: status = %d location = %q", tc.path, rec.Code, rec.Header().Get("Location"))
		}
	}
	if git.settings.Name != "Alice" || git.settings.Email != "alice@example.dev" || git.settings.Auth != GitAuthHTTPS || git.generated != 1 {
		t.Errorf("git = %+v", git)
	}
}

func TestGitAuthRejectsUnknownMode(t *testing.T) {
	rec := doForm(newTestServer(&fakeT3{}), http.MethodPost, "/_admin/git/auth", "alice", url.Values{"auth": {"gitlab"}})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
}

func TestGenerateExistingSSHKeyRedirects(t *testing.T) {
	rec := do(newTestServerWithGit(&fakeT3{}, &fakeGit{err: ErrSSHKeyExists}), http.MethodPost, "/_admin/git/ssh-key", "alice")
	if rec.Code != http.StatusSeeOther {
		t.Errorf("status = %d, want 303", rec.Code)
	}
}

func TestGitErrorsRenderServerError(t *testing.T) {
	h := newTestServerWithGit(&fakeT3{}, &fakeGit{err: errors.New("boom")})
	for _, tc := range []struct {
		method, path string
		form         url.Values
	}{
		{http.MethodPost, "/_admin/git/identity", nil},
		{http.MethodPost, "/_admin/git/auth", url.Values{"auth": {"ssh"}}},
		{http.MethodPost, "/_admin/git/ssh-key", nil},
	} {
		rec := doForm(h, tc.method, tc.path, "alice", tc.form)
		if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "Could not") {
			t.Errorf("%s %s: status = %d", tc.method, tc.path, rec.Code)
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
