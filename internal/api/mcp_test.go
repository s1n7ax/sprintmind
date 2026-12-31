package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/s1n7ax/sprintmind/internal/addedmcp"
	"github.com/s1n7ax/sprintmind/internal/domain"
	"github.com/s1n7ax/sprintmind/internal/store"
)

// Added MCP servers: saved secrets never come back from the API, names
// that belong to another server are refused with the reason, and the
// provider's sign-in redirect needs no session.
func TestMCPServersAPI(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	m := &addedmcp.Manager{St: st, Dir: t.TempDir(), Configured: map[string]domain.ConfiguredMCPServer{"playwright": {Name: "playwright", Kind: domain.MCPCommand}}}
	h := (&Server{Auth: &Auth{Token: "tok", Secret: []byte("s")}, Store: st, MCP: m}).Handler()
	do := func(method, path, body string, signedIn bool) (int, string) {
		t.Helper()
		r := httptest.NewRequest(method, path, bytes.NewReader([]byte(body)))
		r.Header.Set("X-Requested-With", "sprintmind")
		if signedIn {
			r.Header.Set("Authorization", "Bearer tok")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}

	code, body := do("POST", "/api/mcp/servers", `{"name":"sentry","kind":"remote","url":"https://s.example/mcp","headers":[{"name":"Authorization","value":"Bearer header-secret"}]}`, true)
	if code != http.StatusCreated || strings.Contains(body, "header-secret") || !strings.Contains(body, `"headers":["Authorization"]`) {
		t.Fatalf("add = %d %s", code, body)
	}
	code, body = do("POST", "/api/mcp/servers", `{"name":"cmd","kind":"command","command":"npx","env":[{"name":"KEY","value":"env-secret"}]}`, true)
	if code != http.StatusCreated || strings.Contains(body, "env-secret") {
		t.Fatalf("add = %d %s", code, body)
	}
	code, body = do("PUT", "/api/mcp/servers/cmd", `{"kind":"command","command":"uvx","env":[{"name":"KEY"}]}`, true)
	if code != http.StatusOK || strings.Contains(body, "env-secret") || !strings.Contains(body, `"command":"uvx"`) {
		t.Fatalf("edit = %d %s", code, body)
	}
	code, body = do("GET", "/api/mcp/servers", "", true)
	if code != http.StatusOK || strings.Contains(body, "secret") || !strings.Contains(body, `"configured":[{"name":"playwright"`) {
		t.Fatalf("list = %d %s", code, body)
	}
	for _, name := range []string{"sprintmind", "playwright"} {
		code, body = do("POST", "/api/mcp/servers", `{"name":"`+name+`","kind":"remote","url":"https://x.example/mcp"}`, true)
		if code != http.StatusBadRequest || !strings.Contains(body, "pick another name") {
			t.Fatalf("add %s = %d %s", name, code, body)
		}
	}
	if code, _ = do("GET", "/api/mcp/servers", "", false); code != http.StatusUnauthorized {
		t.Fatalf("list without a session = %d", code)
	}
	// Reaches the handler (not the sign-in wall): a stale state says so.
	code, body = do("GET", addedmcp.CallbackPath+"?state=stale&code=x", "", false)
	if code != http.StatusBadRequest || !strings.Contains(body, "no longer waiting") {
		t.Fatalf("callback = %d %s", code, body)
	}
	if code, _ = do("DELETE", "/api/mcp/servers/cmd", "", true); code != http.StatusOK {
		t.Fatalf("delete = %d", code)
	}
}

// A project's own servers and those of its MCP file: secrets never come
// back, an approval of an old version is a conflict, and the two paths name
// different servers.
func TestProjectMCPServersAPI(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	p, err := st.CreateProject(t.Context(), domain.Project{Name: "demo", Repo: "acme/demo", DefaultBranch: "main", Agent: domain.AgentClaude})
	if err != nil {
		t.Fatal(err)
	}
	file := `{"mcpServers":{"sentry":{"type":"http","url":"https://f.example/mcp","headers":{"Authorization":"file-secret"}}}}`
	m := &addedmcp.Manager{St: st, Dir: t.TempDir(), ProjectDir: t.TempDir(),
		ReadFile: func(context.Context, domain.Project) ([]byte, error) { return []byte(file), nil }}
	h := (&Server{Auth: &Auth{Token: "tok", Secret: []byte("s")}, Store: st, MCP: m}).Handler()
	base := fmt.Sprintf("/api/projects/%d/mcp", p.ID)
	do := func(method, path, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-Requested-With", "sprintmind")
		r.Header.Set("Authorization", "Bearer tok")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want || strings.Contains(w.Body.String(), "secret-") || strings.Contains(w.Body.String(), "file-secret") {
			t.Fatalf("%s %s = %d %s, want %d without secrets", method, path, w.Code, w.Body, want)
		}
		return w.Body.String()
	}
	do("POST", base+"/servers", `{"name":"sentry","kind":"remote","url":"https://a.example/mcp","headers":[{"name":"X-K","value":"secret-app"}]}`, 201)
	do("POST", base+"/servers", `{"name":"sprintmind","kind":"command","command":"npx"}`, 400)
	do("POST", "/api/projects/99/mcp/servers", `{"name":"x","kind":"command","command":"npx"}`, 404)
	do("GET", "/api/projects/99/mcp/servers", "", 404)

	var l addedmcp.ProjectList
	list := func() {
		t.Helper()
		l = addedmcp.ProjectList{}
		if err := json.Unmarshal([]byte(do("GET", base+"/servers", "", 200)), &l); err != nil {
			t.Fatal(err)
		}
	}
	list()
	if len(l.Added) != 1 || len(l.File) != 1 || l.File[0].Status != addedmcp.FileWaiting || !l.File[0].Overridden {
		t.Fatalf("list = %+v", l)
	}
	approve := `{"hash":%q,"kind":"remote","headers":[{"name":"Authorization","value":"secret-file"}]}`
	do("POST", base+"/file/sentry/approve", fmt.Sprintf(approve, "old"), 409)
	do("POST", base+"/file/sentry/approve", fmt.Sprintf(approve, l.File[0].File.Hash), 200)
	do("PUT", base+"/file/sentry", `{"kind":"remote","browser":true,"headers":[{"name":"Authorization"}]}`, 200)
	list()
	if e := l.File[0]; e.Status != addedmcp.FileApproved || !e.Approved.Browser || l.Added[0].Browser {
		t.Fatalf("after the edit: %+v", l)
	}
	do("DELETE", base+"/file/sentry", "", 200)
	list()
	if len(l.Added) != 1 || l.File[0].Approved != nil {
		t.Fatalf("after taking the approval back: %+v", l)
	}
	do("DELETE", base+"/servers/sentry", "", 200)
	if body := do("GET", "/api/mcp/servers", "", 200); !strings.Contains(body, `"added":[]`) {
		t.Fatalf("global list = %s", body)
	}
}

// After the provider's redirect the browser lands on the settings of the
// project the server belongs to; a failed sign-in links there.
func TestProjectSignInReturnsToTheProject(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var up *httptest.Server
	up = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/mcp":
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+up.URL+`/.well-known/oauth-protected-resource/mcp"`)
			w.WriteHeader(http.StatusUnauthorized)
		case "/.well-known/oauth-protected-resource/mcp":
			fmt.Fprintf(w, `{"resource":"%[1]s/mcp","authorization_servers":["%[1]s"]}`, up.URL)
		case "/.well-known/oauth-authorization-server":
			fmt.Fprintf(w, `{"issuer":"%[1]s","authorization_endpoint":"%[1]s/authorize","token_endpoint":"%[1]s/token","response_types_supported":["code"],"code_challenge_methods_supported":["S256"]}`, up.URL)
		case "/token":
			fmt.Fprint(w, `{"access_token":"a","token_type":"Bearer","expires_in":3600}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer up.Close()
	p, err := st.CreateProject(t.Context(), domain.Project{Name: "demo", Repo: "acme/demo", DefaultBranch: "main", Agent: domain.AgentClaude})
	if err != nil {
		t.Fatal(err)
	}
	m := &addedmcp.Manager{St: st, Dir: t.TempDir(), ProjectDir: t.TempDir()}
	h := (&Server{Auth: &Auth{Token: "tok", Secret: []byte("s")}, Store: st, MCP: m}).Handler()
	if _, err := m.Add(t.Context(), p.ID, addedmcp.Input{Name: "tracker", Kind: domain.MCPSignIn, URL: up.URL + "/mcp", ClientID: "cid"}); err != nil {
		t.Fatal(err)
	}
	back := func(q string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("POST", fmt.Sprintf("/api/projects/%d/mcp/servers/tracker/sign-in", p.ID), nil)
		r.Header.Set("X-Requested-With", "sprintmind")
		r.Header.Set("Authorization", "Bearer tok")
		r.Header.Set("Origin", "https://app.example")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var res struct{ URL string }
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || w.Code != 200 {
			t.Fatalf("sign-in = %d %s", w.Code, w.Body)
		}
		u, _ := url.Parse(res.URL)
		w = httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", addedmcp.CallbackPath+"?state="+url.QueryEscape(u.Query().Get("state"))+q, nil))
		return w
	}
	link := fmt.Sprintf("/#/settings/project/%d", p.ID)
	if w := back("&error=access_denied"); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `href="`+link+`"`) {
		t.Fatalf("refused = %d %s", w.Code, w.Body)
	}
	if w := back("&code=c"); w.Code != http.StatusSeeOther || w.Header().Get("Location") != link {
		t.Fatalf("signed in = %d %q %s", w.Code, w.Header().Get("Location"), w.Body)
	}
	if l, _ := m.ListProject(t.Context(), p.ID); l.Added[0].SignIn != domain.MCPSignedIn {
		t.Fatalf("list = %+v", l)
	}
}
