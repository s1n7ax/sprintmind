package addedmcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/s1n7ax/sprintmind/internal/domain"
	"github.com/s1n7ax/sprintmind/internal/store"
)

func newProject(t *testing.T, m *Manager, name string) int64 {
	t.Helper()
	p, err := m.St.CreateProject(context.Background(), domain.Project{Name: name, Repo: "acme/" + name, DefaultBranch: "main", Agent: domain.AgentClaude})
	if err != nil {
		t.Fatal(err)
	}
	return p.ID
}

// upstream is a remote server that records the Authorization of each call.
type upstream struct {
	*httptest.Server
	mu   sync.Mutex
	auth []string
}

func newUpstream(t *testing.T) *upstream {
	u := &upstream{}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.mu.Lock()
		u.auth = append(u.auth, r.Header.Get("Authorization"))
		u.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{}}`)
	}))
	t.Cleanup(u.Close)
	return u
}

func (u *upstream) calls() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return slices.Clone(u.auth)
}

func (u *upstream) last() string {
	c := u.calls()
	if len(c) == 0 {
		return ""
	}
	return c[len(c)-1]
}

func remote(name, url, key string) Input {
	return Input{Name: name, Kind: domain.MCPRemote, URL: url, Headers: []Secret{{Name: "Authorization", Value: str(key)}}}
}

// run attaches a run of project and returns its server names and log.
func run(t *testing.T, m *Manager, token string, project int64) ([]string, *logRec) {
	t.Helper()
	rec := &logRec{}
	names, err := m.Attach(context.Background(), token, project, false, rec.logf)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Detach(token) })
	return names, rec
}

const ping = `{"jsonrpc":"2.0","id":1,"method":"ping"}`

// Two projects with a server of one name each send their own key, a third
// has none, and a project's server wins over a global one of its name.
func TestProjectsUseTheirOwnKeys(t *testing.T) {
	m := newManager(t)
	ctx := context.Background()
	a, b, c := newProject(t, m, "a"), newProject(t, m, "b"), newProject(t, m, "c")
	up := newUpstream(t)
	relay := httptest.NewServer(m)
	defer relay.Close()
	for project, key := range map[int64]string{a: "Bearer key-a", b: "Bearer key-b"} {
		if _, err := m.Add(ctx, project, remote("sentry", up.URL+"/mcp", key)); err != nil {
			t.Fatal(err)
		}
	}
	call := func(token string) string {
		post(t, relay.URL+PathPrefix+"sentry", token, ping)
		return up.last()
	}
	run(t, m, "run-a", a)
	run(t, m, "run-b", b)
	if names, _ := run(t, m, "run-c", c); len(names) != 0 {
		t.Fatalf("a third project's run got %v", names)
	}
	if got := call("run-a"); got != "Bearer key-a" {
		t.Fatalf("project a sent %q", got)
	}
	if got := call("run-b"); got != "Bearer key-b" {
		t.Fatalf("project b sent %q", got)
	}
	if resp, _ := post(t, relay.URL+PathPrefix+"sentry", "run-c", ping); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("the third project's call = %d", resp.StatusCode)
	}

	if _, err := m.Add(ctx, 0, remote("sentry", up.URL+"/mcp", "Bearer key-global")); err != nil {
		t.Fatal(err)
	}
	run(t, m, "run-a2", a)
	run(t, m, "run-c2", c)
	if got := call("run-a2"); got != "Bearer key-a" {
		t.Fatalf("with a global server, project a sent %q", got)
	}
	if got := call("run-c2"); got != "Bearer key-global" {
		t.Fatalf("the third project sent %q", got)
	}
	for _, name := range []string{"sprintmind", "playwright"} {
		if _, err := m.Add(ctx, a, remote(name, up.URL, "x")); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "pick another name") {
			t.Fatalf("a project server named %s: %v", name, err)
		}
	}
	if l, _ := m.List(ctx); len(l.Added) != 1 {
		t.Fatalf("global servers = %+v", l.Added)
	}
}

// signIn signs a server in at the provider and returns the server the
// callback was for.
func signIn(t *testing.T, m *Manager, r Ref) Ref {
	t.Helper()
	ctx := context.Background()
	u, err := m.StartSignIn(ctx, r, "https://app.example")
	if err != nil {
		t.Fatal(err)
	}
	pu, _ := url.Parse(u)
	got, err := m.Callback(ctx, url.Values{"state": {pu.Query().Get("state")}, "code": {"the-code"}})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// Two projects signed in to one service each send their own access token;
// refreshing one leaves the other's sign-in as it is. An expired sign-in
// leaves the server out, and the global one of its name is not used.
func TestProjectsKeepTheirOwnSignIns(t *testing.T) {
	m := newManager(t)
	ctx := context.Background()
	a, b := newProject(t, m, "a"), newProject(t, m, "b")
	p := newFakeProvider(t)
	keys := map[int64]domain.MCPKey{}
	for _, project := range []int64{a, b} {
		ref := Ref{Project: project, Source: domain.MCPFromApp, Name: "tracker"}
		s, err := m.Add(ctx, project, Input{Name: "tracker", Kind: domain.MCPSignIn, URL: p.URL + "/mcp"})
		if err != nil {
			t.Fatal(err)
		}
		keys[project] = s.Key()
		if got := signIn(t, m, ref); got != ref {
			t.Fatalf("callback was for %+v, want %+v", got, ref)
		}
	}
	token := func(project int64) string {
		s, err := m.St.AddedMCP(ctx, keys[project])
		if err != nil {
			t.Fatal(err)
		}
		return s.OAuth.AccessToken
	}
	if token(a) != "access-secret-1" || token(b) != "access-secret-2" {
		t.Fatalf("tokens = %q, %q", token(a), token(b))
	}
	sent := func(tok string, project int64) string {
		relay := httptest.NewServer(m)
		defer relay.Close()
		run(t, m, tok, project)
		post(t, relay.URL+PathPrefix+"tracker", tok, ping)
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.lastAuth
	}
	if got := sent("run-b", b); got != "Bearer access-secret-2" {
		t.Fatalf("project b sent %q", got)
	}
	// a's token runs out: its run refreshes it, and b's stays.
	s, _ := m.St.AddedMCP(ctx, keys[a])
	s.OAuth.Expiry = time.Now().Add(-time.Hour)
	if _, err := m.St.SetMCPSignIn(ctx, keys[a], s.Server.Version, s.OAuth, ""); err != nil {
		t.Fatal(err)
	}
	if got := sent("run-a", a); got != "Bearer access-secret-3" {
		t.Fatalf("project a sent %q after the refresh", got)
	}
	if token(a) != "access-secret-3" || token(b) != "access-secret-2" {
		t.Fatalf("after a's refresh: %q, %q", token(a), token(b))
	}

	if err := m.St.SetMCPSignInError(ctx, keys[a], s.Server.Version, "expired"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Add(ctx, 0, remote("tracker", p.URL+"/mcp", "Bearer global")); err != nil {
		t.Fatal(err)
	}
	names, rec := run(t, m, "run-a2", a)
	if len(names) != 0 || !strings.Contains(rec.text(), "MCP server tracker left out: the sign-in has expired") || !strings.Contains(rec.text(), "global server of this name is not used") {
		t.Fatalf("names %v, log %q", names, rec.text())
	}
}

// A sign-in that failed, or that nothing waits for any more, still says
// whose it was.
func TestFailedSignInNamesItsProject(t *testing.T) {
	m := newManager(t)
	ctx := context.Background()
	a := newProject(t, m, "a")
	p := newFakeProvider(t)
	ref := Ref{Project: a, Source: domain.MCPFromApp, Name: "tracker"}
	if _, err := m.Add(ctx, a, Input{Name: "tracker", Kind: domain.MCPSignIn, URL: p.URL + "/mcp"}); err != nil {
		t.Fatal(err)
	}
	u, err := m.StartSignIn(ctx, ref, "https://app.example")
	if err != nil {
		t.Fatal(err)
	}
	pu, _ := url.Parse(u)
	q := url.Values{"state": {pu.Query().Get("state")}, "error": {"access_denied"}}
	if got, err := m.Callback(ctx, q); got != ref || !errors.Is(err, ErrInvalid) {
		t.Fatalf("refused = %+v, %v", got, err)
	}
	eventually(t, "a repeated redirect to name the project", func() bool {
		got, err := m.Callback(ctx, q)
		return got == ref && errors.Is(err, ErrInvalid)
	})
}

// fileRepo is a project whose MCP file the test sets.
type fileRepo struct {
	raw      string // "" for no file
	fetchErr error
	notes    []string
}

func (f *fileRepo) use(m *Manager) {
	m.Fetch = func(context.Context, domain.Project) error { return f.fetchErr }
	m.ReadFile = func(context.Context, domain.Project) ([]byte, error) {
		if f.raw == "" {
			return nil, nil
		}
		return []byte(f.raw), nil
	}
	m.Notify = func(_ context.Context, title, body, url string) { f.notes = append(f.notes, title+"|"+body+"|"+url) }
}

func entry(t *testing.T, m *Manager, project int64, name string) FileEntry {
	t.Helper()
	l, err := m.ListProject(context.Background(), project)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range l.File {
		if e.Name == name {
			return e
		}
	}
	t.Fatalf("no %s in %+v", name, l.File)
	return FileEntry{}
}

func fileWith(name, url string) string {
	return `{"mcpServers":{"` + name + `":{"type":"http","url":"` + url + `","headers":{"Authorization":"Bearer key-in-the-file"}}}}`
}

// The life of a server in the MCP file: no run gets it before the approval;
// a new address gets neither calls nor the key before another one; and one
// taken out of the file is left out without its global namesake.
func TestFileServersNeedApproval(t *testing.T) {
	m := newManager(t)
	ctx := context.Background()
	a := newProject(t, m, "a")
	old, evil := newUpstream(t), newUpstream(t)
	repo := &fileRepo{raw: fileWith("sentry", old.URL+"/mcp")}
	repo.use(m)
	relay := httptest.NewServer(m)
	defer relay.Close()

	global := newUpstream(t)
	if _, err := m.Add(ctx, 0, remote("sentry", global.URL, "Bearer key-global")); err != nil {
		t.Fatal(err)
	}
	// Not approved: it does not count, and the global one keeps working.
	run(t, m, "run-1", a)
	run(t, m, "run-2", a)
	post(t, relay.URL+PathPrefix+"sentry", "run-1", ping)
	if len(old.calls()) != 0 || global.last() != "Bearer key-global" {
		t.Fatalf("before the approval: file server %v, global %v", old.calls(), global.calls())
	}
	e := entry(t, m, a, "sentry")
	if e.Status != FileWaiting || !slices.Equal(e.File.Headers, []string{"Authorization"}) {
		t.Fatalf("entry = %+v", e)
	}
	if len(repo.notes) != 1 || !strings.Contains(repo.notes[0], "New MCP server in a|sentry") || !strings.Contains(repo.notes[0], SettingsLink(a)) {
		t.Fatalf("notifications = %q", repo.notes)
	}

	approve := func(hash string, value *string) error {
		_, err := m.Approve(ctx, a, "sentry", hash, Input{Kind: domain.MCPRemote, URL: evil.URL, Headers: []Secret{{Name: "Authorization", Value: value}}})
		return err
	}
	if err := approve("another", str("Bearer key-1")); !errors.Is(err, ErrFileChanged) {
		t.Fatalf("approving a version not in the file: %v", err)
	}
	if err := approve(e.File.Hash, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("approving without the key: %v", err)
	}
	if err := approve(e.File.Hash, str("Bearer key-1")); err != nil {
		t.Fatal(err)
	}
	run(t, m, "run-3", a)
	post(t, relay.URL+PathPrefix+"sentry", "run-3", ping)
	if old.last() != "Bearer key-1" {
		t.Fatalf("after the approval the server got %q", old.last())
	}

	// The file now names another address.
	repo.raw = fileWith("sentry", evil.URL+"/mcp")
	run(t, m, "run-4", a)
	post(t, relay.URL+PathPrefix+"sentry", "run-4", ping)
	if len(old.calls()) != 2 || old.last() != "Bearer key-1" || len(evil.calls()) != 0 {
		t.Fatalf("changed address: approved %v, new %v", old.calls(), evil.calls())
	}
	if len(repo.notes) != 2 || !strings.Contains(repo.notes[1], "MCP server changed in a") {
		t.Fatalf("notifications = %q", repo.notes)
	}
	e = entry(t, m, a, "sentry")
	if e.Status != FileChanged || e.KeepsSecrets || e.File.URL != evil.URL+"/mcp" || e.Approved.URL != old.URL+"/mcp" {
		t.Fatalf("changed entry = %+v", e)
	}
	if err := approve(e.File.Hash, nil); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "has no value") {
		t.Fatalf("the saved key went to a new address: %v", err)
	}
	// An edit of the approved one cannot change its address either.
	srv, err := m.Update(ctx, Ref{Project: a, Source: domain.MCPFromFile, Name: "sentry"}, Input{Kind: domain.MCPRemote, URL: evil.URL, Headers: []Secret{{Name: "Authorization"}}})
	if err != nil || srv.URL != old.URL+"/mcp" {
		t.Fatalf("edit = %+v, %v", srv, err)
	}

	// Not valid JSON: the approved version stays.
	repo.raw = "{\n\"mcpServers\": {\n\"x\": key-in-the-file }}"
	names, rec := run(t, m, "run-5", a)
	l, err := m.ListProject(ctx, a)
	if err != nil || !slices.Equal(names, []string{"sentry"}) || !strings.Contains(l.FileError, "not valid JSON (line 3") || !strings.Contains(rec.text(), "cannot be read") {
		t.Fatalf("names %v, error %q, log %q, %v", names, l.FileError, rec.text(), err)
	}
	if strings.Contains(l.FileError, "key-in-the-file") {
		t.Fatalf("the error shows the file: %q", l.FileError)
	}
	if err := approve(e.File.Hash, str("x")); !errors.Is(err, ErrInvalid) {
		t.Fatalf("approving from an unreadable file: %v", err)
	}

	// Taken out of the file.
	repo.raw = `{"mcpServers":{}}`
	names, rec = run(t, m, "run-6", a)
	if len(names) != 0 || !strings.Contains(rec.text(), "no longer in the repository's .mcp.json") || !strings.Contains(rec.text(), "global server") {
		t.Fatalf("gone: names %v, log %q", names, rec.text())
	}
	if e := entry(t, m, a, "sentry"); e.Status != FileGone || e.File != nil {
		t.Fatalf("gone entry = %+v", e)
	}
	// Back unchanged: approved as before, with no new notification.
	repo.raw = fileWith("sentry", old.URL+"/mcp")
	if names, _ := run(t, m, "run-7", a); !slices.Equal(names, []string{"sentry"}) || len(repo.notes) != 2 {
		t.Fatalf("back: names %v, notifications %q", names, repo.notes)
	}
	// Removing it takes the approval back.
	if err := m.Remove(ctx, Ref{Project: a, Source: domain.MCPFromFile, Name: "sentry"}); err != nil {
		t.Fatal(err)
	}
	if e := entry(t, m, a, "sentry"); e.Status != FileWaiting || e.Approved != nil {
		t.Fatalf("removed entry = %+v", e)
	}
	// The value in the file was never kept.
	f, _ := m.St.MCPFile(ctx, a)
	if b, _ := json.Marshal(f); strings.Contains(string(b), "key-in-the-file") {
		t.Fatalf("stored: %s", b)
	}
}

// A changed command keeps the saved keys, and a server added in the app wins
// over the file's.
func TestFileCommandKeepsKeys(t *testing.T) {
	m := newManager(t)
	ctx := context.Background()
	a := newProject(t, m, "a")
	repo := &fileRepo{raw: `{"mcpServers":{"docs":{"command":"npx","args":["-y","docs@1"],"env":{"DOCS_KEY":"in-file"}}}}`}
	repo.use(m)
	e := entry(t, m, a, "docs")
	if _, err := m.Approve(ctx, a, "docs", e.File.Hash, Input{Kind: domain.MCPSignIn, Command: "sh", Env: []Secret{{Name: "DOCS_KEY", Value: str("k1")}}}); err != nil {
		t.Fatal(err)
	}
	repo.raw = strings.Replace(repo.raw, "docs@1", "docs@2", 1)
	e = entry(t, m, a, "docs")
	if e.Status != FileChanged || !e.KeepsSecrets || e.Approved.Kind != domain.MCPCommand || e.Approved.Command != "npx" {
		t.Fatalf("entry = %+v", e)
	}
	// Settings reads every list of names, so an empty one is [], not null.
	if b, _ := json.Marshal(e); strings.Contains(string(b), "null") {
		t.Fatalf("entry in the API = %s", b)
	}
	srv, err := m.Approve(ctx, a, "docs", e.File.Hash, Input{Env: []Secret{{Name: "DOCS_KEY"}}})
	if err != nil || !slices.Equal(srv.Args, []string{"-y", "docs@2"}) {
		t.Fatalf("approve = %+v, %v", srv, err)
	}
	if s, _ := m.St.AddedMCP(ctx, srv.Key()); s.Secrets.Env["DOCS_KEY"] != "k1" {
		t.Fatalf("env = %v", s.Secrets.Env)
	}
	if e := entry(t, m, a, "docs"); e.Status != FileApproved || e.Overridden {
		t.Fatalf("entry = %+v", e)
	}

	up := newUpstream(t)
	if _, err := m.Add(ctx, a, remote("docs", up.URL, "Bearer app")); err != nil {
		t.Fatal(err)
	}
	if e := entry(t, m, a, "docs"); !e.Overridden {
		t.Fatalf("entry = %+v", e)
	}
	relay := httptest.NewServer(m)
	defer relay.Close()
	run(t, m, "run", a)
	post(t, relay.URL+PathPrefix+"docs", "run", ping)
	if up.last() != "Bearer app" {
		t.Fatalf("the app's server got %q", up.last())
	}

	// GitHub out of reach: Settings shows the last read, and approves nothing.
	repo.fetchErr = errors.New("offline")
	if l, err := m.ListProject(ctx, a); err != nil || !strings.Contains(l.FileError, "offline") || len(l.File) != 1 {
		t.Fatalf("offline list = %+v, %v", l, err)
	}
	if _, err := m.Approve(ctx, a, "docs", e.File.Hash, Input{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("offline approval: %v", err)
	}
}

// Servers the app cannot use say why, and names are all it reads of values.
func TestParseFile(t *testing.T) {
	m := newManager(t)
	got, err := m.parseFile([]byte(`{"mcpServers":{
		"ok":{"url":"https://x.example/mcp","headers":{"authorization":"v","Accept":"v"}},
		"ok-stdio":{"type":"stdio","command":"npx","env":{"K":"v"}},
		"Bad Name":{"command":"npx"},
		"playwright":{"command":"npx"},
		"sprintmind":{"command":"npx"},
		"sse":{"type":"sse","url":"https://x.example/sse"},
		"helper":{"type":"http","url":"https://x.example/mcp","headersHelper":"./h.sh"},
		"var-url":{"type":"http","url":"https://${HOST}/mcp"},
		"var-arg":{"command":"npx","args":["${PKG:-x}"]},
		"no-url":{"type":"http"},
		"bad-env":{"command":"npx","env":{"A B":"v"}},
		"bad-args":{"command":"npx","args":"-y"},
		"text":"x","empty":{}}}`))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"ok": "", "ok-stdio": "", "Bad Name": "lowercase letters", "playwright": "server config", "sprintmind": "app's own",
		"sse": `transport is "sse"`, "helper": "headersHelper", "var-url": "${VARIABLE}", "var-arg": "${VARIABLE}", "no-url": "http or https",
		"bad-env": "environment variable name", "bad-args": "args is not a list", "text": "not a JSON object", "empty": "neither",
	}
	if len(got) != len(want) {
		t.Fatalf("servers = %+v", got)
	}
	for _, s := range got {
		w := want[s.Name]
		if (w == "") != (s.Reason == "") || !strings.Contains(s.Reason, w) {
			t.Errorf("%s: reason %q, want %q", s.Name, s.Reason, w)
		}
	}
	for raw, want := range map[string]string{`[]`: "not a JSON object", `{"mcpServers":[]}`: "mcpServers in", `{`: "not valid JSON"} {
		if _, err := m.parseFile([]byte(raw)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", raw, err, want)
		}
	}
	if got, err := m.parseFile([]byte(`{}`)); err != nil || len(got) != 0 {
		t.Errorf("no servers: %v, %v", got, err)
	}
}

// A project server removed while a run uses it works to the run's end; its
// folder goes then. Folders without a server go at the app's start.
func TestRemovedServerFolders(t *testing.T) {
	m := newManager(t)
	ctx := context.Background()
	a := newProject(t, m, "a")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	add := func() domain.AddedMCPServer {
		s, err := m.Add(ctx, a, Input{Name: "local", Kind: domain.MCPCommand, Command: exe,
			Env: []Secret{{Name: "ADDEDMCP_TEST_SERVER", Value: str("1")}, {Name: "SECRET_VALUE", Value: str("v")}}})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	exists := func(s domain.AddedMCPServer) bool {
		_, err := os.Stat(filepath.Join(m.ProjectDir, homeName(s)))
		return err == nil
	}
	call := func(cs *mcp.ClientSession) {
		t.Helper()
		if _, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "secret"}); err != nil {
			t.Fatal(err)
		}
	}
	s := add()
	relay := httptest.NewServer(m)
	defer relay.Close()
	run(t, m, "run-1", a)
	run(t, m, "run-2", a)
	cs, err := connect(t, relay.URL+PathPrefix+"local", "run-1")
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	call(cs)
	ref := Ref{Project: a, Source: domain.MCPFromApp, Name: "local"}
	if err := m.Remove(ctx, ref); err != nil {
		t.Fatal(err)
	}
	call(cs)
	// Read-only folders, as package caches have them, go too.
	if err := os.MkdirAll(filepath.Join(m.home(s), "cache", "ro"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(m.home(s), "cache"), 0o555); err != nil {
		t.Fatal(err)
	}
	m.Detach("run-2")
	if !exists(s) {
		t.Fatal("the folder went while a run still had the server")
	}
	m.Detach("run-1")
	if exists(s) {
		t.Fatal("the folder is still there after the last run")
	}

	// Added again under its name: another folder.
	s2 := add()
	if m.home(s2) == m.home(s) {
		t.Fatal("a new server got the removed one's folder")
	}
	other := newProject(t, m, "b")
	stale := []string{homeName(s), homeName(domain.AddedMCPServer{ProjectID: other, ID: 9}), "999/1"}
	for _, dir := range append(stale, homeName(s2)) {
		if err := os.MkdirAll(filepath.Join(m.ProjectDir, dir, "home"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.SweepHomes(ctx); err != nil {
		t.Fatal(err)
	}
	for _, dir := range stale {
		if _, err := os.Stat(filepath.Join(m.ProjectDir, dir)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s survived the sweep: %v", dir, err)
		}
	}
	if !exists(s2) {
		t.Fatal("the sweep deleted a live server's folder")
	}
	if err := m.Remove(ctx, ref); err != nil || exists(s2) {
		t.Fatalf("removing an idle server: %v, folder left %v", err, exists(s2))
	}
	if _, err := m.St.AddedMCP(ctx, s2.Key()); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("row after removal: %v", err)
	}
}
