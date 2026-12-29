package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/s1n7ax/sprintmind/internal/domain"
	"github.com/s1n7ax/sprintmind/internal/orchestrator"
)

const (
	orgPAT = "github_pat_org"
	myPAT  = "github_pat_me"
)

// orgAndMine is a GitHub with an organization's fine-grained token that also
// lists more public repositories of the user, and the user's own token.
func orgAndMine(t *testing.T) *fakeGH {
	f := newFakeGH(t)
	f.addRepo(orgPAT, "Syntxio", "app")
	f.addRepo(orgPAT, "Syntxio", "site")
	f.private["Syntxio/app"] = true
	f.addRepo(myPAT, "s1n7ax", "notes")
	f.addRepo(myPAT, "s1n7ax", "dots")
	f.addRepo(myPAT, "s1n7ax", "vim")
	f.public[orgPAT] = []string{"s1n7ax/notes", "s1n7ax/dots", "s1n7ax/vim"}
	return f
}

// The private repositories a fine-grained token reaches tell its owner, not
// the public ones of others, and each call uses the owner's token even when
// the other one was added first.
func TestTokenOwnerFromPrivateRepos(t *testing.T) {
	f := orgAndMine(t)
	tk, _ := newTokens(t, f)
	ctx := context.Background()
	tok, err := tk.Add(ctx, "", orgPAT)
	if err != nil {
		t.Fatal(err)
	}
	if tok.Owner != "Syntxio" || !slices.Equal(tok.Repos, []string{"Syntxio/app", "Syntxio/site"}) {
		t.Errorf("token = %s %v, want Syntxio's alone", tok.Owner, tok.Repos)
	}
	if tok, err = tk.Add(ctx, "", myPAT); err != nil || tok.Owner != "s1n7ax" || len(tok.Repos) != 3 {
		t.Errorf("personal token = %+v, %v", tok, err)
	}
	for _, repo := range []string{"s1n7ax/notes", "Syntxio/app"} {
		if _, err := tk.CreateIssue(ctx, repo, "t", "b"); err != nil {
			t.Fatal(err)
		}
	}
	if used := f.usedBy(orgPAT); !slices.Contains(used, "POST /repos/Syntxio/app/issues") || slices.Contains(used, "POST /repos/s1n7ax/notes/issues") {
		t.Errorf("the organization's token served %v", used)
	}
	if used := f.usedBy(myPAT); !slices.Contains(used, "POST /repos/s1n7ax/notes/issues") {
		t.Errorf("the personal token served %v", used)
	}
}

// A token stored with the wrong owner is corrected by the check at start.
func TestTokenOwnerCorrectedOnRefresh(t *testing.T) {
	f := orgAndMine(t)
	tk, _ := newTokens(t, f)
	ctx := context.Background()
	tok, err := tk.St.CreateGitHubToken(ctx, domain.GitHubToken{Label: "Syntxio", Owner: "s1n7ax",
		Repos: []string{"Syntxio/app", "s1n7ax/notes", "s1n7ax/dots"}}, orgPAT)
	if err != nil {
		t.Fatal(err)
	}
	tk.RefreshAll(ctx)
	if tok, err = tk.St.GitHubToken(ctx, tok.ID); err != nil || tok.Owner != "Syntxio" || len(tok.Repos) != 2 {
		t.Errorf("token = %+v, %v", tok, err)
	}
}

// Without a private repository, and for a classic token, the whole list and
// the owner most of it belongs to stay.
func TestTokenOwnerWithoutPrivateRepos(t *testing.T) {
	for _, secret := range []string{"github_pat_public", "ghp_classic"} {
		f := newFakeGH(t)
		f.addRepo(secret, "me", "one")
		f.private["me/one"] = secret == "ghp_classic"
		f.public[secret] = []string{"org/a", "org/b"}
		tk, _ := newTokens(t, f)
		if tok, err := tk.Add(context.Background(), "", secret); err != nil || tok.Owner != "org" || len(tok.Repos) != 3 {
			t.Errorf("%s: token = %+v, %v", secret, tok, err)
		}
	}
}

// CI is read from GitHub Actions when check runs are refused, and the next
// token is tried when that is refused too. When no token may, the error
// names the tokens and permissions, and nothing is marked broken.
func TestTokensMissingPermission(t *testing.T) {
	f := newFakeGH(t)
	f.addRepo("one", "org", "app")
	f.mu.Lock()
	f.owners["two"] = "org"
	f.mu.Unlock()
	tk, _ := newTokens(t, f)
	ctx := context.Background()
	for _, s := range []string{"one", "two"} {
		if _, err := tk.Add(ctx, s, s); err != nil {
			t.Fatal(err)
		}
	}
	deny := func(tok string, ps ...string) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.deny[tok], f.used = ps, nil
	}

	if p, err := tk.Pull(ctx, "org/app", 7); err != nil || p.CI != "success" || p.ActionsOnly {
		t.Errorf("Pull = %+v, %v", p, err)
	}
	deny("one", "checks")
	if p, err := tk.Pull(ctx, "org/app", 7); err != nil || p.CI != "success" || !p.ActionsOnly || p.Checks[0].ID != 5 {
		t.Errorf("Pull from Actions = %+v, %v", p, err)
	}
	if used := f.usedBy("two"); len(used) != 0 {
		t.Errorf("the second token served %v", used)
	}

	deny("one", "checks", "actions", "issues")
	if p, err := tk.Pull(ctx, "org/app", 7); err != nil || p.CI != "success" || p.ActionsOnly {
		t.Errorf("Pull with the second token = %+v, %v", p, err)
	}
	if ps, err := tk.ListPulls(ctx, "org/app"); err != nil || len(ps) != 1 || ps[0].CI != "success" {
		t.Errorf("ListPulls with the second token = %+v, %v", ps, err)
	}
	if n, err := tk.CreateIssue(ctx, "org/app", "t", "b"); err != nil || n != 7 {
		t.Errorf("CreateIssue with the second token = %d, %v", n, err)
	}

	deny("two", "checks", "statuses")
	_, err := tk.Pull(ctx, "org/app", 7)
	var missing *orchestrator.MissingPermissionError
	if !errors.As(err, &missing) {
		t.Fatalf("Pull = %v, want a missing permission", err)
	}
	for _, want := range []string{"“one” (org) lacks the permission Actions: read", "“two” (org) lacks the permission Commit statuses: read", "not accessible"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
	if ps, err := tk.ListPulls(ctx, "org/app"); err != nil || len(ps) != 1 || ps[0].CI != "unknown" {
		t.Errorf("ListPulls without CI = %+v, %v", ps, err)
	}
	toks, err := tk.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, tok := range toks {
		if tok.Broken {
			t.Errorf("token %s marked broken", tok.Label)
		}
	}
}

// A second token that does not reach the repository does not hide which
// permission the first one lacks.
func TestTokensMissingPermissionNotHidden(t *testing.T) {
	f := newFakeGH(t)
	f.addRepo("one", "org", "app")
	f.addRepo("other", "org", "site")
	f.only["other"] = "org/site"
	f.deny["one"] = []string{"checks", "actions"}
	tk, _ := newTokens(t, f)
	ctx := context.Background()
	for _, s := range []string{"one", "other"} {
		if _, err := tk.Add(ctx, s, s); err != nil {
			t.Fatal(err)
		}
	}
	_, err := tk.Pull(ctx, "org/app", 7)
	var missing *orchestrator.MissingPermissionError
	if !errors.As(err, &missing) || !strings.Contains(err.Error(), "“one” (org) lacks the permission Actions: read") {
		t.Errorf("Pull = %v", err)
	}
}
