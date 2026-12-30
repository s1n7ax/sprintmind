package api

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/s1n7ax/sprintmind/internal/config"
	"github.com/s1n7ax/sprintmind/internal/orchestrator"
	"github.com/s1n7ax/sprintmind/internal/store"
	"github.com/s1n7ax/sprintmind/internal/sysstat"
)

// /api/state carries the latest CPU, RAM and disk sample, with null for a
// value that could not be read.
func TestStateSystem(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	o := orchestrator.New(orchestrator.Options{Config: cfg, Store: st})
	ram, used, total := 64, uint64(16<<30), uint64(25<<30)
	srv := &Server{Auth: &Auth{Token: "tok", Secret: []byte("s")}, Orch: o, Store: st,
		System: func() sysstat.Sample {
			return sysstat.Sample{At: 1_700_000_000_000, RAM: &ram, DiskUsed: &used, DiskTotal: &total}
		}}
	get := func() string {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/state", nil)
		r.Header.Set("Authorization", "Bearer tok")
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("GET /api/state = %d %s", w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	if want := `"system":{"at":1700000000000,"cpu":null,"ram":64,"ramUsed":null,"ramTotal":null,"diskUsed":17179869184,"diskTotal":26843545600}`; !strings.Contains(get(), want) {
		t.Fatalf("state lacks %s", want)
	}
	// Nothing works: the working list is empty, not null.
	if want := `"working":[]`; !strings.Contains(get(), want) {
		t.Fatalf("state lacks %s", want)
	}
	srv.System = nil
	if want := `"system":{"at":0,"cpu":null,"ram":null,"ramUsed":null,"ramTotal":null,"diskUsed":null,"diskTotal":null}`; !strings.Contains(get(), want) {
		t.Fatalf("state lacks %s", want)
	}
}

// /api/system/history carries the readings of the last hour, only to a
// signed-in browser.
func TestSystemHistory(t *testing.T) {
	srv := &Server{Auth: &Auth{Token: "tok", Secret: []byte("s")}}
	get := func(auth string) (int, string) {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/system/history", nil)
		r.Header.Set("Authorization", auth)
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)
		return w.Code, strings.TrimSpace(w.Body.String())
	}
	if code, body := get("Bearer tok"); code != 200 || body != "[]" {
		t.Fatalf("no readings: %d %s, want an empty list", code, body)
	}
	cpu := 12
	srv.SystemHistory = func() []sysstat.Sample { return []sysstat.Sample{{At: 1000}, {At: 11000, CPU: &cpu}} }
	code, body := get("Bearer tok")
	if code != 200 || !strings.HasPrefix(body, `[{"at":1000,"cpu":null,`) || !strings.Contains(body, `{"at":11000,"cpu":12,`) {
		t.Fatalf("history = %d %s", code, body)
	}
	if code, _ := get("Bearer wrong"); code != 401 {
		t.Fatalf("without a sign-in: %d, want 401", code)
	}
}
