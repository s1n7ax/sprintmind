package app

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"slices"
	"sync"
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
	// Until the app listens, stopping it cuts its start short, which Serve
	// reports as an error.
	listening := &logWatch{text: "msg=listening", seen: make(chan struct{})}
	done := make(chan error, 1)
	go func() {
		done <- Serve(ctx, cfg, fstest.MapFS{}, "test", slog.New(slog.NewTextHandler(listening, nil)))
	}()
	select {
	case <-listening.seen:
	case err := <-done:
		t.Fatalf("the app stopped: %v", err)
	case <-time.After(30 * time.Second):
		t.Fatal("the app did not start")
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

// logWatch is a log output that closes seen once a line holds text.
type logWatch struct {
	text string
	seen chan struct{}
	once sync.Once
}

func (w *logWatch) Write(line []byte) (int, error) {
	if bytes.Contains(line, []byte(w.text)) {
		w.once.Do(func() { close(w.seen) })
	}
	return len(line), nil
}
