package admin

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func fakeBinary(t *testing.T, stdout string, exitCode int) (CLI, string) {
	t.Helper()
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args")
	outFile := filepath.Join(dir, "out")
	if err := os.WriteFile(outFile, []byte(stdout), 0o600); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + argsFile + "\ncat " + outFile + "\necho oops >&2\nexit " + strconv.Itoa(exitCode) + "\n"
	bin := filepath.Join(dir, "t3")
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil { //nolint:gosec // test stub must be executable
		t.Fatal(err)
	}
	return CLI{Binary: bin, BaseDir: "/home/node/.t3", BaseURL: "https://alice-t3.example.dev"}, argsFile
}

func readArgs(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(strings.Fields(string(b)), " ")
}

func TestCLICreatePairing(t *testing.T) {
	cli, args := fakeBinary(t, `{"id":"p1","credential":"ABC","expiresAt":"2026-10-02T23:54:10.074Z","pairUrl":"https://alice-t3.example.dev/pair#token=ABC"}`, 0)
	p, err := cli.CreatePairing(context.Background(), "MacBook")
	if err != nil {
		t.Fatal(err)
	}
	if p.ID != "p1" || p.Credential != "ABC" || p.PairURL != "https://alice-t3.example.dev/pair#token=ABC" || p.ExpiresAt.IsZero() {
		t.Errorf("pairing = %+v", p)
	}
	want := "auth pairing create --base-url https://alice-t3.example.dev --label MacBook --json --base-dir /home/node/.t3"
	if got := readArgs(t, args); got != want {
		t.Errorf("args = %q, want %q", got, want)
	}
}

func TestCLIRejectsIncompletePairing(t *testing.T) {
	cli, _ := fakeBinary(t, `{"id":"p1"}`, 0)
	if _, err := cli.CreatePairing(context.Background(), "Laptop"); err == nil {
		t.Fatal("accepted incomplete pairing")
	}
}

func TestCLIPairingActive(t *testing.T) {
	cli, args := fakeBinary(t, `[{"id":"p1"},{"id":"p2"}]`, 0)
	for id, want := range map[string]bool{"p2": true, "used": false} {
		if got, err := cli.PairingActive(context.Background(), id); err != nil || got != want {
			t.Errorf("%s: active = %t, err = %v", id, got, err)
		}
	}
	if got := readArgs(t, args); got != "auth pairing list --json --base-dir /home/node/.t3" {
		t.Errorf("args = %q", got)
	}
	cli, _ = fakeBinary(t, "", 1)
	if _, err := cli.PairingActive(context.Background(), "p1"); err == nil {
		t.Fatal("expected a CLI error")
	}
}

func TestCLIListSessions(t *testing.T) {
	cli, args := fakeBinary(t, `[{"sessionId":"s1","method":"bearer-access-token","client":{"label":"probe","deviceType":"bot"},"connected":false,"issuedAt":"2026-10-02T23:49:10.436Z","expiresAt":"2026-11-01T23:49:10.436Z","lastConnectedAt":null}]`, 0)
	sessions, err := cli.ListSessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0].ID != "s1" || sessions[0].Client.Label != "probe" || sessions[0].LastConnectedAt != nil {
		t.Errorf("sessions = %+v", sessions)
	}
	if got := readArgs(t, args); got != "auth session list --json --base-dir /home/node/.t3" {
		t.Errorf("args = %q", got)
	}
}

func TestCLIRevokeSession(t *testing.T) {
	cli, args := fakeBinary(t, "Revoked session s1.\n", 0)
	if err := cli.RevokeSession(context.Background(), "s1"); err != nil {
		t.Fatal(err)
	}
	if got := readArgs(t, args); got != "auth session revoke s1 --base-dir /home/node/.t3" {
		t.Errorf("args = %q", got)
	}
}

func TestCLIFailureIncludesStderr(t *testing.T) {
	cli, _ := fakeBinary(t, "", 1)
	_, err := cli.ListSessions(context.Background())
	if err == nil || !strings.Contains(err.Error(), "oops") {
		t.Errorf("err = %v, want stderr included", err)
	}
}

func TestCLIRejectsMalformedOutput(t *testing.T) {
	cli, _ := fakeBinary(t, "not json", 0)
	if _, err := cli.ListSessions(context.Background()); err == nil {
		t.Error("expected decode error")
	}
}
