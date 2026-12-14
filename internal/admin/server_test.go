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
	created  int
	label    string
	sessions []Session
	revoked  []string
	err      error
}

func (f *fakeT3) CreatePairing(_ context.Context, label string) (Pairing, error) {
	f.created++
	f.label = label
	return f.pairing, f.err
}

func (f *fakeT3) PairingActive(_ context.Context, id string) (bool, error) {
	return f.pairing.ID == id, f.err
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
		{http.MethodGet, "/_admin/pair/p1", "mallory"},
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
	for _, want := range []string{"Firefox", "<span>Linux</span>", "Seen 2026-10-01 12:00 UTC", "Expires 2026-11-01 00:00 UTC", `<span class="owner-name">alice</span>`, "<h1", `action="/_admin/sessions/sess-1/revoke"`, `href="/_admin/?pair=new"`} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q", want)
		}
	}
}

func TestPairingMethods(t *testing.T) {
	for _, action := range []string{"desktop", "qr"} {
		t.Run(action, func(t *testing.T) {
			t3 := &fakeT3{pairing: Pairing{
				ID:         "p1",
				Credential: "ABC123",
				PairURL:    "https://alice-t3.example.dev/pair#token=ABC123",
				ExpiresAt:  time.Date(2026, 10, 2, 12, 5, 0, 0, time.UTC),
			}}
			form := url.Values{"label": {"Work <laptop>"}, "action": {action}}
			rec := doForm(newTestServer(t3), http.MethodPost, "/_admin/pair", "alice", form)
			if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || t3.created != 1 {
				t.Fatalf("status = %d, cache = %q, created = %d", rec.Code, rec.Header().Get("Cache-Control"), t3.created)
			}
			body := rec.Body.String()
			for _, want := range []string{
				"Work &lt;laptop&gt;", `src="data:image/png;base64,`, "2026-10-02 12:05 UTC",
				"Copy URL", "Copy token", ">ABC123</code>", t3.pairing.PairURL,
				`encodeURIComponent("p1")`, "Open in T3 Code", "Generate new code",
			} {
				if !strings.Contains(body, want) {
					t.Errorf("body missing %q", want)
				}
			}
			_, rest, ok := strings.Cut(body, `href="t3code://pair?`)
			query, _, _ := strings.Cut(rest, `"`)
			params, err := url.ParseQuery(query)
			if !ok || err != nil || params.Get("pairingUrl") != t3.pairing.PairURL {
				t.Error("desktop link did not contain the complete pairing URL")
			}
			if strings.Contains(body, "location.href =") != (action == "desktop") {
				t.Errorf("unexpected app launch behavior for %s", action)
			}
		})
	}
}

func TestPairStatus(t *testing.T) {
	t3 := &fakeT3{pairing: Pairing{ID: "p1", Credential: "secret"}}
	h := newTestServer(t3)
	for id, want := range map[string]int{"p1": http.StatusNoContent, "used": http.StatusGone} {
		rec := do(h, http.MethodGet, "/_admin/pair/"+id, "alice")
		if rec.Code != want || rec.Body.Len() != 0 || rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: status = %d, body length = %d, cache = %q", id, rec.Code, rec.Body.Len(), rec.Header().Get("Cache-Control"))
		}
	}
	t3.err = errors.New("CLI unavailable")
	if rec := do(h, http.MethodGet, "/_admin/pair/p1", "alice"); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503", rec.Code)
	}
}

func TestIndexPairsFirstAndAdditionalDevices(t *testing.T) {
	for _, tc := range []struct {
		path string
		t3   *fakeT3
	}{
		{"/_admin/", &fakeT3{}},
		{"/_admin/?pair=new", paired()},
	} {
		git := &fakeGit{settings: gitconfig.GitSettings{Name: "Alice", Auth: gitconfig.GitAuthToken}}
		rec := do(newTestServerWithGit(tc.t3, git), http.MethodGet, tc.path, "alice")
		body := rec.Body.String()
		for _, want := range []string{"Pair a device", `name="label" required`, `action="/_admin/pair"`, "Open in T3 Code", "Show QR code", `id="git"`, "Alice", "token supplied"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: body missing %q", tc.path, want)
			}
		}
		if rec.Code != http.StatusOK || tc.t3.created != 0 || strings.Contains(body, "Copy token") || strings.Contains(body, "Copy URL") {
			t.Errorf("%s: expected the initial form without pairing credentials", tc.path)
		}
	}
}

func TestPairRequiresDeviceName(t *testing.T) {
	t3 := &fakeT3{}
	h := newTestServer(t3)
	for _, label := range []string{"", "   ", "- -", "--"} {
		rec := doForm(h, http.MethodPost, "/_admin/pair", "alice", url.Values{"label": {label}})
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Enter a device name") || t3.created != 0 {
			t.Errorf("label %q: status = %d, created = %d", label, rec.Code, t3.created)
		}
	}
}

func TestPairLabelsTheDevice(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"  Work   laptop ", "Work laptop"},
		{"--base-dir /tmp", "base-dir /tmp"},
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
		rec := doForm(h, tc.method, tc.path, "alice", url.Values{"label": {"Phone"}})
		if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "Could not") {
			t.Errorf("%s %s: status = %d", tc.method, tc.path, rec.Code)
		}
	}
}

func TestPairQRCodeFailureRendersServerError(t *testing.T) {
	t3 := &fakeT3{pairing: Pairing{PairURL: strings.Repeat("x", 8000)}}
	if rec := doForm(newTestServer(t3), http.MethodPost, "/_admin/pair", "alice", url.Values{"label": {"Phone"}}); rec.Code != http.StatusInternalServerError {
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
