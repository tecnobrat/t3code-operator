package admin

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Config struct {
	OIDCURL    string
	Owner      string
	UserHeader string
	BaseURL    string
	BasePath   string
	Listen     string
	BaseDir    string
	Home       string
}

func ConfigFromEnv(getenv func(string) string) (Config, error) {
	cfg := Config{
		OIDCURL:    getenv("T3CODE_ADMIN_OIDC_URL"),
		Owner:      getenv("T3CODE_ADMIN_OWNER"),
		UserHeader: getenv("T3CODE_ADMIN_USER_HEADER"),
		BaseURL:    getenv("T3CODE_ADMIN_BASE_URL"),
		BasePath:   getenv("T3CODE_ADMIN_BASE_PATH"),
		Listen:     getenv("T3CODE_ADMIN_LISTEN"),
		BaseDir:    getenv("T3CODE_ADMIN_T3_BASE_DIR"),
		Home:       getenv("HOME"),
	}
	var errs []error
	for _, required := range []struct{ name, value string }{
		{"T3CODE_ADMIN_OWNER", cfg.Owner},
		{"T3CODE_ADMIN_BASE_URL", cfg.BaseURL},
		{"T3CODE_ADMIN_BASE_PATH", cfg.BasePath},
		{"T3CODE_ADMIN_LISTEN", cfg.Listen},
		{"T3CODE_ADMIN_T3_BASE_DIR", cfg.BaseDir},
		{"HOME", cfg.Home},
	} {
		if required.value == "" {
			errs = append(errs, fmt.Errorf("%s is required", required.name))
		}
	}
	if cfg.OIDCURL == "" {
		if cfg.UserHeader == "" {
			errs = append(errs, errors.New("T3CODE_ADMIN_USER_HEADER is required"))
		}
	} else if u, err := url.Parse(cfg.OIDCURL); err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RequestURI() != "/" || u.Fragment != "" || cfg.UserHeader != "" {
		errs = append(errs, errors.New("expected an HTTPS operator origin and no identity header in OIDC mode"))
	}
	return cfg, errors.Join(errs...)
}

func Run(ctx context.Context, ln net.Listener, cfg Config, t3 T3, git Git, log *slog.Logger) error {
	server := &Server{
		OIDCURL: cfg.OIDCURL,
		Owner:   cfg.Owner, UserHeader: cfg.UserHeader, BasePath: cfg.BasePath,
		Hostname: strings.TrimPrefix(cfg.BaseURL, "https://"),
		T3:       t3, Git: git, Log: log,
	}
	srv := &http.Server{Handler: server.Handler(), ReadHeaderTimeout: 10 * time.Second}

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	log.Info("admin server listening", "addr", ln.Addr().String(), "basePath", cfg.BasePath)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}
