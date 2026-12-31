package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/s1n7ax/sprintmind/internal/config"
	"github.com/s1n7ax/sprintmind/internal/cursor"
	"github.com/s1n7ax/sprintmind/internal/domain"
)

// withCursor gives the server a fake Cursor that accepts keys starting with
// "good".
func withCursor(t *testing.T) func(*config.Config, *Server) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key, _, _ := r.BasicAuth()
		switch {
		case !strings.HasPrefix(key, "good"):
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"code":"error","message":"Invalid User API Key"}`)
		case r.URL.Path == "/v1/repositories":
			fmt.Fprint(w, `{"items":[{"url":"https://github.com/o/a"},{"url":"https://github.com/o/b"}]}`)
		default:
			fmt.Fprint(w, `{"apiKeyName":"laptop"}`)
		}
	}))
	t.Cleanup(api.Close)
	return func(_ *config.Config, s *Server) { s.Cursor = &cursor.Service{St: s.Store, APIURL: api.URL} }
}

// A Cursor key is added, replaced and never shown; one Cursor rejects is not
// saved and the answer says why.
func TestCursorKeyEndpoints(t *testing.T) {
	f := newAPIFixture(t, withCursor(t))
	code, msg := f.do("POST", "/api/accounts/cursor", `{"key":"stale"}`, nil)
	if code != http.StatusBadRequest || !strings.Contains(msg, "not saved") || !strings.Contains(msg, "Invalid User API Key") {
		t.Fatalf("rejected key = %d %s", code, msg)
	}
	var a domain.Account
	code, msg = f.do("POST", "/api/accounts/cursor", `{"key":" good-1 "}`, &a)
	if code != http.StatusOK || a.Kind != domain.AccountCursor || a.Label != "laptop" || a.Repos != 2 {
		t.Fatalf("add = %d %s", code, msg)
	}
	if strings.Contains(msg, "good-1") {
		t.Fatalf("the answer shows the key: %s", msg)
	}
	path := fmt.Sprintf("/api/accounts/%d/key", a.ID)
	if code, msg := f.do("PUT", path, `{"key":"stale"}`, nil); code != http.StatusBadRequest {
		t.Fatalf("replace with a rejected key = %d %s", code, msg)
	}
	if code, msg := f.do("PUT", path, `{"key":"good-2"}`, nil); code != http.StatusOK {
		t.Fatalf("replace = %d %s", code, msg)
	}
	if key, _ := f.st.AccountToken(t.Context(), a.ID); key != "good-2" {
		t.Fatalf("stored key = %q", key)
	}
}

// serverState is what these tests read of GET /api/state.
type serverState struct {
	Models   map[domain.AgentKind][]string `json:"models"`
	Settings Settings                      `json:"settings"`
}

// With some AI services switched off in Settings, the server offers nothing
// of them and refuses them, whatever asks for it.
func TestPlatformsSwitchedOff(t *testing.T) {
	f := newAPIFixture(t, withCursor(t))
	for _, bad := range []string{`[]`, `["curser"]`} {
		if code, msg := f.do("PUT", "/api/settings", `{"dailyCapUsd":9,"platforms":`+bad+`}`, nil); code != http.StatusBadRequest {
			t.Fatalf("platforms %s = %d %s", bad, code, msg)
		}
	}
	var st serverState
	f.do("GET", "/api/state", "", &st)
	if !slices.Equal(st.Settings.Platforms, domain.Platforms) || st.Settings.DailyCapUSD != 0 {
		t.Fatalf("a refused change was saved: %+v", st.Settings)
	}
	on := []domain.Platform{domain.PlatformChatGPT, domain.PlatformCursor}
	var saved Settings
	if code, msg := f.do("PUT", "/api/settings", `{"platforms":["cursor","chatgpt"]}`, &saved); code != http.StatusOK || !slices.Equal(saved.Platforms, on) {
		t.Fatalf("PUT = %d %s", code, msg)
	}
	st = serverState{}
	f.do("GET", "/api/state", "", &st)
	if !slices.Equal(st.Settings.Platforms, on) {
		t.Fatalf("platforms = %v", st.Settings.Platforms)
	}
	if len(st.Models) != 1 || len(st.Models[domain.AgentPi]) == 0 {
		t.Fatalf("models = %v", st.Models)
	}
	for _, m := range st.Models[domain.AgentPi] {
		if p, _ := domain.PiModel(m); !slices.Contains(on, p) {
			t.Errorf("the picker offers %s", m)
		}
	}

	p, err := f.st.CreateProject(t.Context(), domain.Project{Name: "p", Repo: "o/p", DefaultBranch: "main", Agent: domain.AgentPi, Model: "cursor/composer-2.5"})
	if err != nil {
		t.Fatal(err)
	}
	proj := fmt.Sprintf("/api/projects/%d", p.ID)
	for _, tc := range []struct{ method, path, body, names string }{
		{"POST", "/api/accounts", `{"label":"x","token":"sk-ant"}`, "Claude"},
		{"POST", "/api/skills/benchmark", ``, "Claude"},
		{"PATCH", proj, `{"agent":"claude","model":"opus"}`, "Claude"},
		{"PATCH", proj, `{"model":"openai/gpt-5.5"}`, "OpenRouter"},
		{"POST", proj + "/tickets", `{"idea":"an idea","agent":"claude","model":"opus"}`, "Claude"},
		{"POST", proj + "/tickets", `{"idea":"an idea","agent":"pi","model":"openai/gpt-5.5"}`, "OpenRouter"},
		{"POST", proj + "/schedules", `{"name":"s","prompt":"p","cron":"0 9 * * *","agent":"claude","model":"opus"}`, "Claude"},
	} {
		code, msg := f.do(tc.method, tc.path, tc.body, nil)
		if want := "this server may not use " + tc.names; code != http.StatusBadRequest || !strings.Contains(msg, want) || !strings.Contains(msg, "use the ChatGPT plan or Cursor instead") {
			t.Errorf("%s %s %s = %d %s, want 400 with %q", tc.method, tc.path, tc.body, code, msg, want)
		}
	}
	// A schedule that names no agent runs on what this server offers.
	var sc domain.Schedule
	if code, msg := f.do("POST", proj+"/schedules", `{"name":"s","prompt":"p","cron":"0 9 * * *"}`, &sc); code >= 300 {
		t.Fatalf("schedule = %d %s", code, msg)
	}
	if sc.Agent != domain.AgentPi || sc.Model != st.Models[domain.AgentPi][0] {
		t.Fatalf("schedule on %s %s", sc.Agent, sc.Model)
	}
	if code, msg := f.do("POST", "/api/accounts/cursor", `{"key":"good"}`, nil); code != http.StatusOK {
		t.Fatalf("a Cursor key = %d %s", code, msg)
	}
	if code, msg := f.do("POST", "/api/accounts/chatgpt/signin", `{}`, nil); code != http.StatusOK {
		t.Fatalf("a ChatGPT sign-in = %d %s", code, msg)
	}
}

// Every platform is offered until one is switched off, and Cursor's chips
// can be replaced.
func TestEveryPlatformByDefault(t *testing.T) {
	f := newAPIFixture(t)
	var def serverState
	f.do("GET", "/api/state", "", &def)
	var onCursor []string
	for _, m := range def.Models[domain.AgentPi] {
		if strings.HasPrefix(m, domain.CursorModelPrefix) {
			onCursor = append(onCursor, m)
		}
	}
	auto := []string{"cursor/auto-smart@balanced", "cursor/auto-smart@intelligence", "cursor/auto-smart@cost"}
	if len(onCursor) <= len(auto) || !slices.Equal(onCursor[:len(auto)], auto) || slices.Contains(onCursor, "cursor/auto-smart") {
		t.Fatalf("Cursor models = %q", onCursor)
	}
	if code, body := f.do("PUT", "/api/settings", `{"cursorModels":["cursor/auto-smart","composer-3"]}`, nil); code != http.StatusOK {
		t.Fatalf("PUT = %d %s", code, body)
	}
	var st serverState
	f.do("GET", "/api/state", "", &st)
	pi := st.Models[domain.AgentPi]
	if !slices.Equal(st.Settings.Platforms, domain.Platforms) || len(st.Models[domain.AgentClaude]) == 0 || !slices.Equal(pi[len(pi)-2:], []string{"cursor/auto-smart", "cursor/composer-3"}) {
		t.Fatalf("state = %+v", st)
	}
}

type notified struct {
	ev          domain.NotifyEvent
	title, body string
}

// fakePush records notifications; the rest of Push is not used.
type fakePush struct {
	Push
	sent []notified
}

func (p *fakePush) Notify(_ context.Context, ev domain.NotifyEvent, title, body, _ string) {
	p.sent = append(p.sent, notified{ev, title, body})
}

// The update script's report becomes a push notification.
func TestUpdateFailedNotifies(t *testing.T) {
	push := &fakePush{}
	f := newAPIFixture(t, func(_ *config.Config, s *Server) { s.Push = push })
	body, _ := json.Marshal(map[string]string{"message": "Version abc did not start."})
	if code, msg := f.do("POST", "/api/update-failed", string(body), nil); code != http.StatusOK {
		t.Fatalf("report = %d %s", code, msg)
	}
	if len(push.sent) != 1 || push.sent[0].ev != domain.NotifyUpdate || push.sent[0].body != "Version abc did not start." {
		t.Fatalf("sent = %+v", push.sent)
	}
	if code, _ := f.do("POST", "/api/update-failed", `{}`, nil); code != http.StatusBadRequest {
		t.Fatalf("an empty report = %d", code)
	}
}
