package sandbox

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBlocked(t *testing.T) {
	for line, want := range map[string]bool{
		"bwrap: setting up uid map: Permission denied": true,
		"bwrap: No permissions to create a new namespace, likely because the kernel does not allow non-privileged user namespaces.": true,
		"bwrap: Creating new namespace failed: nesting depth or /proc/sys/user/max_*_namespaces exceeded (ENOSPC)":                  false,
		"bwrap: Can't find source path /nope: No such file or directory":                                                            false,
		"the test printed bwrap: setting up uid map: Permission denied":                                                             false,
	} {
		if got := Blocked(line); (got != nil) != want {
			t.Errorf("Blocked(%q) = %v", line, got)
		}
	}
	msg := Blocked("bwrap: setting up uid map: Permission denied").Error()
	if !strings.Contains(msg, "`colima ssh -- sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0`") || strings.Contains(msg, "bwrap") {
		t.Errorf("message = %q", msg)
	}
}

func TestCheck(t *testing.T) {
	fake := func(script string) Config {
		bin := filepath.Join(t.TempDir(), "bwrap")
		if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		return Config{Bwrap: bin, Workdir: "/tmp"}
	}
	ctx := context.Background()
	if err := fake("exit 0").Check(ctx, []string{"true"}); err != nil {
		t.Errorf("a sandbox that starts: %v", err)
	}
	var blocked *BlockedError
	if err := fake("echo 'bwrap: setting up uid map: Permission denied' >&2; exit 1").Check(ctx, []string{"true"}); !errors.As(err, &blocked) {
		t.Errorf("a refused namespace: %v", err)
	}
	err := fake("echo 'bwrap: execvp true: No such file or directory' >&2; exit 1").Check(ctx, []string{"true"})
	if err == nil || errors.As(err, &blocked) || !strings.Contains(err.Error(), "execvp") {
		t.Errorf("another failure: %v", err)
	}
	if err := (Config{Bwrap: "/nonexistent/bwrap", Workdir: "/tmp"}).Check(ctx, []string{"true"}); err == nil {
		t.Error("no bwrap: no error")
	}
}

// TestCheckRealSandbox checks with a real bubblewrap, where it works.
func TestCheckRealSandbox(t *testing.T) {
	bwrap, err := exec.LookPath("bwrap")
	if err != nil {
		t.Skip("bwrap not installed")
	}
	if err := exec.Command(bwrap, "--unshare-all", "--ro-bind", "/", "/", "true").Run(); err != nil {
		t.Skipf("user namespaces unavailable: %v", err)
	}
	bin, err := exec.LookPath("true")
	if err != nil {
		t.Skip("no true")
	}
	// Not resolved: coreutils is one program that goes by the name it is called.
	if !strings.HasPrefix(bin, "/nix/store/") {
		t.Skip("true is not in /nix/store")
	}
	if err := (Config{Bwrap: bwrap, Workdir: "/tmp"}).Check(context.Background(), []string{bin}); err != nil {
		t.Error(err)
	}
}
