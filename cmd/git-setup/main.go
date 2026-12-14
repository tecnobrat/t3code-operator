package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/tecnobrat/t3code-operator/internal/gitconfig"
)

func main() {
	os.Exit(run())
}

func run() int {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	g := gitconfig.GitHome{
		Binary:       "git",
		IdentityFile: "/run/t3code-git/identity",
		Home:         os.Getenv("HOME"),
		KeyComment:   os.Getenv("T3CODE_GIT_KEY_COMMENT"),
	}
	auth := gitconfig.GitAuth(os.Getenv("T3CODE_GIT_AUTH"))
	err := g.Configure(ctx, os.Getenv("T3CODE_GIT_NAME"), os.Getenv("T3CODE_GIT_EMAIL"), auth)
	cancel()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Git setup failed. Check your Git configuration and SSH key.")
		// Never fall back to an earlier login when a supplied credential cannot be configured.
		if auth == gitconfig.GitAuthSSH || auth == gitconfig.GitAuthToken {
			return 1
		}
	}
	return 0
}
