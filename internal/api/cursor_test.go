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

func only(p ...domain.Platform) func(*config.Config, *Server) {
	return func(c *config.Config, _ *Server) { c.AllowedPlatforms = p }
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

// A server set up for Cursor only offers nothing else and refuses the rest,
// whatever asks for it.
func TestOnlyCursorAllowed(t *testing.T) {
	f := newAPIFixture(t, withCursor(t), only(domain.PlatformCursor))
	var st struct {
		Models    map[domain.AgentKind][]string `json:"models"`
		Platforms []domain.Platform             `json:"platforms"`
	}
	f.do("GET", "/api/state", "", &st)
	if !slices.Equal(st.Platforms, []domain.Platform{domain.PlatformCursor}) {
		t.Fatalf("platforms = %v", st.Platforms)
	}
	if len(st.Models) != 1 || len(st.Models[domain.AgentPi]) == 0 {
		t.Fatalf("models = %v", st.Models)
	}
	for _, m := range st.Models[domain.AgentPi] {
		if !strings.HasPrefix(m, domain.CursorModelPrefix) {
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
		{"POST", "/api/accounts/chatgpt/signin", `{}`, "the ChatGPT plan"},
		{"POST", "/api/skills/benchmark", ``, "Claude"},
		{"PATCH", proj, `{"agent":"claude","model":"opus"}`, "Claude"},
		{"PATCH", proj, `{"model":"openai/gpt-5.5"}`, "OpenRouter"},
		{"POST", proj + "/tickets", `{"idea":"an idea","agent":"claude","model":"opus"}`, "Claude"},
		{"POST", proj + "/tickets", `{"idea":"an idea","agent":"pi","model":"chatgpt/gpt-5.5"}`, "the ChatGPT plan"},
		{"POST", proj + "/schedules", `{"name":"s","prompt":"p","cron":"0 9 * * *","agent":"claude","model":"opus"}`, "Claude"},
	} {
		code, msg := f.do(tc.method, tc.path, tc.body, nil)
		if want := "this server may not use " + tc.names; code != http.StatusBadRequest || !strings.Contains(msg, want) || !strings.Contains(msg, "allows only Cursor") {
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
}

// Every platform is offered when the setup limits none, and Cursor's chips
// can be replaced.
func TestEveryPlatformByDefault(t *testing.T) {
	f := newAPIFixture(t)
	if code, body := f.do("PUT", "/api/settings", `{"cursorModels":["cursor/auto-smart","composer-3"]}`, nil); code != http.StatusOK {
		t.Fatalf("PUT = %d %s", code, body)
	}
	var st struct {
		Models    map[domain.AgentKind][]string `json:"models"`
		Platforms []domain.Platform             `json:"platforms"`
	}
	f.do("GET", "/api/state", "", &st)
	pi := st.Models[domain.AgentPi]
	if !slices.Equal(st.Platforms, domain.Platforms) || len(st.Models[domain.AgentClaude]) == 0 || !slices.Equal(pi[len(pi)-2:], []string{"cursor/auto-smart", "cursor/composer-3"}) {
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
