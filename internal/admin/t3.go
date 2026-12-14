package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

type Pairing struct {
	ID         string    `json:"id"`
	Credential string    `json:"credential"`
	PairURL    string    `json:"pairUrl"`
	ExpiresAt  time.Time `json:"expiresAt"`
}

type ClientInfo struct {
	Label      string `json:"label"`
	DeviceType string `json:"deviceType"`
	OS         string `json:"os"`
	Browser    string `json:"browser"`
	IPAddress  string `json:"ipAddress"`
}

type Session struct {
	ID              string     `json:"sessionId"`
	Method          string     `json:"method"`
	Client          ClientInfo `json:"client"`
	IssuedAt        time.Time  `json:"issuedAt"`
	ExpiresAt       time.Time  `json:"expiresAt"`
	LastConnectedAt *time.Time `json:"lastConnectedAt"`
}

type T3 interface {
	CreatePairing(ctx context.Context, label string) (Pairing, error)
	PairingActive(ctx context.Context, id string) (bool, error)
	ListSessions(ctx context.Context) ([]Session, error)
	RevokeSession(ctx context.Context, id string) error
}

// CLI drives the `t3 auth` commands, which read and write the server's auth state in BaseDir directly.
type CLI struct {
	Binary  string
	BaseDir string
	BaseURL string
}

func (c CLI) CreatePairing(ctx context.Context, label string) (Pairing, error) {
	var p Pairing
	err := c.runJSON(ctx, &p, "pairing", "create", "--base-url", c.BaseURL, "--label", label)
	if err == nil && (p.ID == "" || p.Credential == "" || p.PairURL == "" || p.ExpiresAt.IsZero()) {
		return Pairing{}, errors.New("incomplete t3 auth pairing response")
	}
	return p, err
}

func (c CLI) PairingActive(ctx context.Context, id string) (bool, error) {
	var links []struct{ ID string }
	if err := c.runJSON(ctx, &links, "pairing", "list"); err != nil {
		return false, err
	}
	for _, link := range links {
		if link.ID == id {
			return true, nil
		}
	}
	return false, nil
}

func (c CLI) ListSessions(ctx context.Context) ([]Session, error) {
	var sessions []Session
	err := c.runJSON(ctx, &sessions, "session", "list")
	return sessions, err
}

func (c CLI) RevokeSession(ctx context.Context, id string) error {
	_, err := c.run(ctx, "session", "revoke", id)
	return err
}

func (c CLI) runJSON(ctx context.Context, out any, args ...string) error {
	stdout, err := c.run(ctx, append(args, "--json")...)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(stdout, out); err != nil {
		return fmt.Errorf("decode t3 auth %s output: %w", strings.Join(args[:2], " "), err)
	}
	return nil
}

func (c CLI) run(ctx context.Context, args ...string) ([]byte, error) {
	var stdout, stderr bytes.Buffer
	//nolint:gosec // fixed binary and subcommands; no shell is involved
	cmd := exec.CommandContext(ctx, c.Binary, append(append([]string{"auth"}, args...), "--base-dir", c.BaseDir)...)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("t3 auth %s: %w: %s", strings.Join(args[:2], " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}
