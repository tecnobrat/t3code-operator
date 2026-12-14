package main

import (
	"context"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"

	"github.com/tecnobrat/t3code-operator/internal/admin"
	"github.com/tecnobrat/t3code-operator/internal/gitconfig"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	cfg, err := admin.ConfigFromEnv(os.Getenv)
	if err != nil {
		log.Error("invalid configuration", "error", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.Listen)
	if err != nil {
		log.Error("listen", "error", err)
		os.Exit(1) //nolint:gocritic // nothing deferred needs to run before exit
	}
	t3 := admin.CLI{Binary: "t3", BaseDir: cfg.BaseDir, BaseURL: cfg.BaseURL}
	git := &gitconfig.GitHome{Binary: "git", Home: cfg.Home}
	if err := admin.Run(ctx, ln, cfg, t3, git, log); err != nil {
		log.Error("admin server failed", "error", err)
		os.Exit(1)
	}
}
