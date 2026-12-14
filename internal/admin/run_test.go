package admin

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func testEnvVars() map[string]string {
	return map[string]string{
		"T3CODE_ADMIN_OWNER":       "alice",
		"T3CODE_ADMIN_USER_HEADER": "X-Auth-User",
		"T3CODE_ADMIN_BASE_URL":    "https://alice.t3.example.dev",
		"T3CODE_ADMIN_BASE_PATH":   "/_admin",
		"T3CODE_ADMIN_LISTEN":      ":3774",
		"T3CODE_ADMIN_T3_BASE_DIR": "/home/node/.t3",
		"HOME":                     "/home/node",
	}
}

func TestConfigFromEnv(t *testing.T) {
	vars := testEnvVars()
	cfg, err := ConfigFromEnv(func(k string) string { return vars[k] })
	if err != nil {
		t.Fatal(err)
	}
	want := Config{Owner: "alice", UserHeader: "X-Auth-User", BaseURL: "https://alice.t3.example.dev", BasePath: "/_admin", Listen: ":3774", BaseDir: "/home/node/.t3", Home: "/home/node"}
	if cfg != want {
		t.Errorf("cfg = %+v, want %+v", cfg, want)
	}
}

func TestConfigFromEnvReportsEveryMissingVar(t *testing.T) {
	_, err := ConfigFromEnv(func(string) string { return "" })
	if err == nil {
		t.Fatal("expected error")
	}
	for name := range testEnvVars() {
		if !strings.Contains(err.Error(), name+" is required") {
			t.Errorf("error %q missing %s", err, name)
		}
	}
}

func TestRunServesUntilCancelled(t *testing.T) {
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	cfg := Config{Owner: "alice", BasePath: "/_admin"}
	go func() {
		done <- Run(ctx, ln, cfg, &fakeT3{}, &fakeGit{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+ln.Addr().String()+"/_admin/healthz", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("healthz status = %d", resp.StatusCode)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Run = %v, want nil after shutdown", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}

func TestRunReturnsServeError(t *testing.T) {
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = ln.Close()
	err = Run(context.Background(), ln, Config{BasePath: "/_admin"}, &fakeT3{}, &fakeGit{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil {
		t.Error("expected error from a closed listener")
	}
}

func TestRunUsesOIDC(t *testing.T) {
	vars := testEnvVars()
	vars["T3CODE_ADMIN_OIDC_URL"] = "https://t3.example.dev"
	read := func(k string) string { return vars[k] }
	if _, err := ConfigFromEnv(read); err == nil {
		t.Fatal("accepted both OIDC and header authentication")
	}
	delete(vars, "T3CODE_ADMIN_USER_HEADER")
	cfg, err := ConfigFromEnv(read)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Run(ctx, ln, cfg, &fakeT3{}, &fakeGit{}, slog.Default()) }()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+ln.Addr().String()+"/_admin/", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "alice.t3.example.dev"
	req.Header.Set("X-Auth-User", "alice")
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 303 || !strings.HasPrefix(res.Header.Get("Location"), cfg.OIDCURL+"/oauth/login?") {
		t.Error("missing OIDC redirect")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
