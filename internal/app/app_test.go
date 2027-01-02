package app

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/fstest"
	"time"

	"github.com/s1n7ax/sprintmind/internal/config"
)

// A new data folder gets the database sprintmind.db and no other one.
func TestServeCreatesItsDatabase(t *testing.T) {
	cfg := config.Default()
	cfg.DataDir = filepath.Join(t.TempDir(), "data")
	cfg.LoginTokenFile = cfg.Path("login-token")
	cfg.Listen, cfg.MCPListen, cfg.PreviewListen = "127.0.0.1:0", "127.0.0.1:0", "127.0.0.1:0"
	cfg.Sandbox, cfg.FakeAgents, cfg.PiBin = false, true, filepath.Join(t.TempDir(), "no-pi")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, cfg, fstest.MapFS{}, "test", slog.New(slog.DiscardHandler)) }()
	// The app writes the login token after it has opened its database.
	deadline := time.After(30 * time.Second)
	for {
		if _, err := os.Stat(cfg.LoginTokenFile); err == nil {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("the app stopped: %v", err)
		case <-deadline:
			t.Fatal("the app did not start")
		case <-time.After(10 * time.Millisecond):
		}
	}
	dbs, err := filepath.Glob(cfg.Path("*.db"))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{cfg.Path("sprintmind.db")}; !slices.Equal(dbs, want) {
		t.Errorf("databases = %v, want %v", dbs, want)
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("the app stopped with %v", err)
	}
}

// Stopping the app while it starts is no failure.
func TestServeStoppedWhileStarting(t *testing.T) {
	cfg := config.Default()
	cfg.DataDir = filepath.Join(t.TempDir(), "data")
	cfg.LoginTokenFile = cfg.Path("login-token")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Serve(ctx, cfg, fstest.MapFS{}, "test", slog.New(slog.DiscardHandler)); err != nil {
		t.Errorf("the app stopped with %v", err)
	}
}
