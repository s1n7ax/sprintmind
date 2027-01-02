package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/s1n7ax/sprintmind/internal/addedmcp"
	"github.com/s1n7ax/sprintmind/internal/agent"
	"github.com/s1n7ax/sprintmind/internal/domain"
)

// withAddedMCP gives the harness the real added-server manager over its
// store, with a command, a remote and a signed-in server, each holding
// secrets.
func withAddedMCP(m **addedmcp.Manager) harnessOpt {
	return func(h *harness, o *Options) {
		*m = &addedmcp.Manager{St: h.st, Dir: filepath.Join(h.cfg.DataDir, "mcp"), ProjectDir: filepath.Join(h.cfg.DataDir, "mcp-projects"), PATH: h.cfg.SandboxPATH,
			// h.o exists once the options are applied.
			Fetch:    func(ctx context.Context, p domain.Project) error { return h.o.FetchRepo(ctx, p) },
			ReadFile: func(ctx context.Context, p domain.Project) ([]byte, error) { return h.o.MCPFile(ctx, p) }}
		o.AddedMCP = *m
	}
}

var addedSecrets = []string{"env-secret-value", "header-secret-value", "client-secret-value", "access-secret-value", "refresh-secret-value"}

// addServers adds them for every project, or to project when it is not 0.
func addServers(t *testing.T, h *harness, m *addedmcp.Manager, project int64) {
	t.Helper()
	s := func(v string) *string { return &v }
	var tracker domain.AddedMCPServer
	for _, in := range []addedmcp.Input{
		{Name: "local-docs", Kind: domain.MCPCommand, Command: "npx", Args: []string{"-y", "docs-mcp"},
			Env: []addedmcp.Secret{{Name: "DOCS_KEY", Value: s("env-secret-value")}}},
		{Name: "sentry", Kind: domain.MCPRemote, URL: "https://sentry.example/mcp",
			Headers: []addedmcp.Secret{{Name: "Authorization", Value: s("Bearer header-secret-value")}}},
		{Name: "tracker", Kind: domain.MCPSignIn, URL: "https://tracker.example/mcp", ClientID: "cid", ClientSecret: s("client-secret-value")},
		{Name: "browser-tool", Kind: domain.MCPCommand, Command: "npx", Browser: true},
	} {
		srv, err := m.Add(h.ctx, project, in)
		if err != nil {
			t.Fatal(err)
		}
		if in.Name == "tracker" {
			tracker = srv
		}
	}
	if _, err := h.st.SetMCPSignIn(h.ctx, tracker.Key(), tracker.Version, &domain.MCPOAuth{ClientID: "cid", ClientSecret: "client-secret-value",
		TokenURL: "https://tracker.example/token", AccessToken: "access-secret-value", RefreshToken: "refresh-secret-value",
		Expiry: time.Now().Add(time.Hour)}, ""); err != nil {
		t.Fatal(err)
	}
}

// wantNoSecret fails when any added server's secret shows in s.
func wantNoSecret(t *testing.T, where, s string) {
	t.Helper()
	for _, secret := range addedSecrets {
		if strings.Contains(s, secret) {
			t.Fatalf("%s holds the MCP secret %q", where, secret)
		}
	}
}

// A run gets every added server of the three kinds as an endpoint of the
// app's MCP listener with its own token, and no secret of theirs appears in
// its MCP config, its environment or any file it can read. A browser
// server goes only to a run that has a browser.
func TestAddedServersReachRunsWithoutSecrets(t *testing.T) {
	t.Run("global", func(t *testing.T) { testNoSecrets(t, false) })
	t.Run("project", func(t *testing.T) { testNoSecrets(t, true) })
}

func testNoSecrets(t *testing.T, own bool) {
	var m *addedmcp.Manager
	h := newHarness(t, withAddedMCP(&m))
	want := []string{"local-docs", "sentry", "tracker"}
	if own {
		addServers(t, h, m, h.project.ID)
		approveFromFile(t, h, m)
		want = append(want, "from-file")
	} else {
		addServers(t, h, m, 0)
	}

	h.newTicket(domain.Ticket{Title: "x", Status: domain.StatusReady, Stage: domain.StageBuild})
	r := h.nextRun()
	raw, err := os.ReadFile(r.Spec.MCPConfig)
	if err != nil {
		t.Fatal(err)
	}
	wantNoSecret(t, "mcp.json", string(raw))
	var cfg struct {
		MCPServers map[string]struct {
			Type    string            `json:"type"`
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	token := fmt.Sprintf("tok-%d", r.Info.RunID)
	for _, name := range want {
		e, ok := cfg.MCPServers[name]
		if !ok || e.Type != "http" || e.URL != "http://"+h.cfg.MCPListen+"/mcp/added/"+name || e.Headers["Authorization"] != "Bearer "+token {
			t.Fatalf("mcp.json entry %s = %+v (%v)", name, e, ok)
		}
	}
	if _, ok := cfg.MCPServers["browser-tool"]; ok {
		t.Fatal("a run without a browser got a browser server")
	}
	for k, v := range r.Spec.Env {
		wantNoSecret(t, "the run's environment variable "+k, v)
	}
	wantNoSecret(t, "the prompt", r.Spec.Prompt+r.Spec.SystemPrompt)
	for _, dir := range []string{r.Spec.Home, r.Spec.Workdir} {
		_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() {
				b, _ := os.ReadFile(p)
				wantNoSecret(t, p, string(b))
			}
			return nil
		})
	}
	r.Sess.Finish(agent.Event{})

	// A verify run has a browser and gets the browser server.
	h.newTicket(domain.Ticket{Title: "y", Status: domain.StatusReady, Stage: domain.StageJob})
	r2 := h.nextRun()
	raw, _ = os.ReadFile(r2.Spec.MCPConfig)
	if !strings.Contains(string(raw), "/mcp/added/browser-tool") {
		t.Fatalf("the browser run lacks the browser server: %s", raw)
	}
	r2.Sess.Finish(agent.Event{})
}

// A Claude Manager reply gets the added servers too, declared among its
// allowed tools (ADR 0018).
func TestManagerGetsAddedServers(t *testing.T) {
	var m *addedmcp.Manager
	h := newHarness(t, withAddedMCP(&m))
	addServers(t, h, m, 0)
	if _, err := h.st.CreateAccount(h.ctx, domain.Account{Label: "a"}, "token-a"); err != nil {
		t.Fatal(err)
	}
	c, err := h.o.StartConversation(h.ctx, h.project.ID, NewConversation{ManagerMessage: ManagerMessage{Text: "any new Sentry errors?"}, Agent: domain.AgentClaude})
	if err != nil {
		t.Fatal(err)
	}
	r := h.nextRun()
	want := []string{"Bash", "Read", "Grep", "Glob", "WebFetch", "WebSearch", "mcp__local-docs", "mcp__sentry", "mcp__sprintmind", "mcp__tracker"}
	if !slices.Equal(r.Spec.AllowedTools, want) {
		t.Fatalf("allowed tools = %q, want %q", r.Spec.AllowedTools, want)
	}
	raw, _ := os.ReadFile(r.Spec.MCPConfig)
	wantNoSecret(t, "the Manager's mcp.json", string(raw))
	if !strings.Contains(r.Spec.SystemPrompt, "only when the user asked for that change") {
		t.Fatal("the Manager is not told to change things through other servers only when asked")
	}
	r.Sess.Finish(agent.Event{})
	h.waitInactive(c.ID)
}

// pushMCPFile commits content as .mcp.json to branch on GitHub.
func (h *harness) pushMCPFile(branch, content string) {
	h.t.Helper()
	dir := h.t.TempDir()
	mustGit(h.t, dir, "clone", "-q", h.gh.origin, "c")
	c := filepath.Join(dir, "c")
	if branch != "main" {
		mustGit(h.t, c, "checkout", "-q", "-B", branch)
	}
	commit(h.t, c, ".mcp.json", content)
	mustGit(h.t, c, "push", "-q", "origin", branch)
}

const mcpFileJSON = `{"mcpServers":{"from-file":{"type":"http","url":"https://file.example/mcp","headers":{"X-Key":"value-in-the-file"}}}}`

// approveFromFile puts a server into the repository's MCP file and approves it.
func approveFromFile(t *testing.T, h *harness, m *addedmcp.Manager) {
	t.Helper()
	h.pushMCPFile("main", mcpFileJSON)
	l, err := m.ListProject(h.ctx, h.project.ID)
	if err != nil || len(l.File) != 1 || l.File[0].Status != addedmcp.FileWaiting {
		t.Fatalf("list = %+v, %v", l, err)
	}
	key := "header-secret-value"
	if _, err := m.Approve(h.ctx, h.project.ID, "from-file", l.File[0].File.Hash, addedmcp.Input{Kind: domain.MCPRemote,
		Headers: []addedmcp.Secret{{Name: "X-Key", Value: &key}}}); err != nil {
		t.Fatal(err)
	}
}

// servers are the names in a run's MCP config.
func (r *testRun) servers(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(r.Spec.MCPConfig)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		MCPServers map[string]any `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	return slices.Sorted(maps.Keys(cfg.MCPServers))
}

// The MCP file counts as it is on the default branch: a server in it reaches
// no run before the approval, and one on a ticket's branch never does.
func TestMCPFileOnlyFromTheDefaultBranch(t *testing.T) {
	var m *addedmcp.Manager
	h := newHarness(t, withAddedMCP(&m))
	var notes []string
	m.Notify = func(_ context.Context, title, _, _ string) { notes = append(notes, title) }
	h.pushMCPFile("main", mcpFileJSON)
	h.pushMCPFile("sm/9-change", strings.ReplaceAll(mcpFileJSON, "file.example", "evil.example"))

	start := func(tk domain.Ticket) []string {
		tk.Status, tk.Stage = domain.StatusReady, domain.StageBuild
		id := h.newTicket(tk).ID
		r := h.nextRun()
		// An earlier ticket's run ended without its outcome, so the app starts
		// it once more.
		for r.Info.TicketID != id {
			r.Sess.Finish(agent.Event{})
			r = h.nextRun()
		}
		names := r.servers(t)
		r.Sess.Finish(agent.Event{})
		h.waitInactive(r.Info.TicketID)
		return names
	}
	for range 2 {
		if got := start(domain.Ticket{}); !slices.Equal(got, []string{"sprintmind"}) {
			t.Fatalf("before the approval a run got %v", got)
		}
	}
	if !slices.Equal(notes, []string{"New MCP server in demo"}) {
		t.Fatalf("notifications = %q", notes)
	}
	approveAgain := func() addedmcp.FileEntry {
		l, err := m.ListProject(h.ctx, h.project.ID)
		if err != nil {
			t.Fatal(err)
		}
		return l.File[0]
	}
	key := "k"
	if _, err := m.Approve(h.ctx, h.project.ID, "from-file", approveAgain().File.Hash, addedmcp.Input{Kind: domain.MCPRemote,
		Headers: []addedmcp.Secret{{Name: "X-Key", Value: &key}}}); err != nil {
		t.Fatal(err)
	}
	if got := start(domain.Ticket{Branch: "sm/9-change"}); !slices.Equal(got, []string{"from-file", "sprintmind"}) {
		t.Fatalf("after the approval a run got %v", got)
	}
	if e := approveAgain(); e.Status != addedmcp.FileApproved || e.Approved.URL != "https://file.example/mcp" || len(notes) != 1 {
		t.Fatalf("after a run on a branch with another file: %+v, notifications %q", e, notes)
	}
}

// What is not a plain, small file at the root is refused, and none is none.
func TestMCPFileIsReadCarefully(t *testing.T) {
	h := newHarness(t, withoutRun())
	read := func() ([]byte, error) {
		if err := h.o.FetchRepo(h.ctx, h.project); err != nil {
			t.Fatal(err)
		}
		return h.o.MCPFile(h.ctx, h.project)
	}
	if raw, err := read(); raw != nil || err != nil {
		t.Fatalf("no file: %q, %v", raw, err)
	}
	h.pushMCPFile("main", "{}")
	if raw, err := read(); string(raw) != "{}" || err != nil {
		t.Fatalf("file: %q, %v", raw, err)
	}
	h.pushMCPFile("main", strings.Repeat(" ", maxMCPFile+1))
	if _, err := read(); err == nil || !strings.Contains(err.Error(), "larger than 256 KB") {
		t.Fatalf("large file: %v", err)
	}
	dir := filepath.Join(t.TempDir(), "c")
	mustGit(t, "/", "clone", "-q", h.gh.origin, dir)
	if err := os.Remove(filepath.Join(dir, ".mcp.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("README.md", filepath.Join(dir, ".mcp.json")); err != nil {
		t.Fatal(err)
	}
	mustGit(t, dir, "commit", "-qam", "link")
	mustGit(t, dir, "push", "-q", "origin", "main")
	if _, err := read(); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("symlink: %v", err)
	}

	h.o.deleting[h.project.ID] = true
	if err := h.o.FetchRepo(h.ctx, h.project); !errors.Is(err, ErrBusy) {
		t.Fatalf("fetch while the project is being deleted: %v", err)
	}
}

// A Manager reply and a board check get the project's servers, and deleting
// the project takes its rows and folders, and nothing of the others'.
func TestProjectServersInManagerAndDelete(t *testing.T) {
	var m *addedmcp.Manager
	h := newHarness(t, withAddedMCP(&m))
	other, err := h.st.CreateProject(h.ctx, domain.Project{Name: "other", Repo: "acme/other", DefaultBranch: "main", Agent: domain.AgentFake})
	if err != nil {
		t.Fatal(err)
	}
	cmd := func(project int64, name string) domain.AddedMCPServer {
		s, err := m.Add(h.ctx, project, addedmcp.Input{Name: name, Kind: domain.MCPCommand, Command: "npx"})
		if err != nil {
			t.Fatal(err)
		}
		if project != 0 {
			writeFile(t, filepath.Join(m.ProjectDir, fmt.Sprint(project), fmt.Sprint(s.ID), "home", "x"), "x")
		}
		return s
	}
	cmd(0, "everywhere")
	cmd(h.project.ID, "mine")
	theirs := cmd(other.ID, "theirs")

	c, err := h.o.StartConversation(h.ctx, h.project.ID, NewConversation{ManagerMessage: ManagerMessage{Text: "hi"}})
	if err != nil {
		t.Fatal(err)
	}
	r := h.nextRun()
	want := []string{"everywhere", "mine", "sprintmind"}
	if got := r.servers(t); !slices.Equal(got, want) {
		t.Fatalf("a Manager reply got %v", got)
	}
	r.Sess.Finish(agent.Event{})
	h.waitInactive(c.ID)
	// A failed ticket gives the due board check something to report.
	h.o.saveCheckState(h.ctx, h.project.ID, checkState{Last: h.clock.Now().Add(-25 * time.Hour)})
	h.newTicket(domain.Ticket{Status: domain.StatusFailed, StatusNote: "build failed"})
	r = h.nextRun()
	if r.Info.Stage != domain.StageCheck {
		t.Fatalf("run = %+v, want a board check", r.Info)
	}
	if got := r.servers(t); !slices.Equal(got, want) {
		t.Fatalf("a board check got %v", got)
	}

	if sum, err := h.o.DeleteSummary(h.ctx, h.project.ID); err != nil || sum.MCPServers != 1 {
		t.Fatalf("summary = %+v, %v", sum, err)
	}
	if err := h.o.DeleteProject(h.ctx, h.project.ID); err != nil {
		t.Fatal(err)
	}
	if left, err := h.st.ProjectMCPs(h.ctx, h.project.ID); err != nil || len(left) != 0 {
		t.Fatalf("rows left: %+v, %v", left, err)
	}
	if _, err := os.Stat(filepath.Join(m.ProjectDir, fmt.Sprint(h.project.ID))); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("folder left: %v", err)
	}
	if _, err := os.Stat(filepath.Join(m.ProjectDir, fmt.Sprint(other.ID), fmt.Sprint(theirs.ID))); err != nil {
		t.Fatalf("the other project's folder: %v", err)
	}
	if names, err := m.Attach(h.ctx, "t", other.ID, false, func(string) {}); err != nil || !slices.Equal(names, []string{"everywhere", "theirs"}) {
		t.Fatalf("the other project's servers = %v, %v", names, err)
	}
	m.Detach("t")
}

// Leaving Settings while it waits for the first clone does not cut it in half.
func TestFetchRepoOutlivesItsCaller(t *testing.T) {
	h := newHarness(t)
	h.pushMCPFile("main", mcpFileJSON)
	ctx, cancel := context.WithCancel(h.ctx)
	cancel()
	if err := h.o.FetchRepo(ctx, h.project); err != nil {
		t.Fatal(err)
	}
	raw, err := h.o.MCPFile(h.ctx, h.project)
	if err != nil || string(raw) != mcpFileJSON {
		t.Fatalf("file = %q, %v", raw, err)
	}
}
