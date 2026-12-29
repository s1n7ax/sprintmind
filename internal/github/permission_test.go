package github

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// deny refuses route like GitHub refuses a fine-grained token.
func (f *fake) deny(route, accepted string) {
	f.on(route, func(w http.ResponseWriter, _ *http.Request) {
		if accepted != "" {
			w.Header().Set("X-Accepted-GitHub-Permissions", accepted)
		}
		w.WriteHeader(http.StatusForbidden)
		_, _ = fmt.Fprint(w, `{"message":"Resource not accessible by personal access token"}`)
	})
}

const checksDenied = "GET /repos/o/r/commits/abc/check-runs"

// When GitHub refuses the check runs, the workflow runs' jobs stand in.
func TestCombinedChecksFromActions(t *testing.T) {
	job := func(id int, st, concl string) Check {
		return Check{Name: fmt.Sprintf("job%d", id), Status: st, Conclusion: concl, URL: fmt.Sprintf("https://ci/%d", id), CheckRunID: int64(id), State: runState(st, concl)}
	}
	itself := func(st string, concl string, state CheckState) Check {
		return Check{Name: "ci", Status: st, Conclusion: concl, URL: "https://ci/9", State: state}
	}
	tests := []struct {
		name          string
		status, concl string // of the workflow run
		jobs          []Check
		extra         []Check // the workflow run as a check
		want          CheckState
	}{
		{"green", "completed", "success", []Check{job(1, "completed", "success"), job(2, "completed", "skipped")}, nil, CheckSuccess},
		{"failed", "completed", "failure", []Check{job(1, "completed", "success"), job(2, "completed", "failure")}, nil, CheckFailure},
		{"running", "in_progress", "", []Check{job(1, "completed", "success"), job(2, "in_progress", "")}, nil, CheckPending},
		{"queued job", "queued", "", []Check{job(1, "queued", "")}, nil, CheckPending},
		{"more jobs to come", "in_progress", "", []Check{job(1, "completed", "success")}, []Check{itself("in_progress", "", CheckPending)}, CheckPending},
		{"queued without jobs", "queued", "", nil, []Check{itself("queued", "", CheckPending)}, CheckPending},
		{"could not start", "completed", "startup_failure", nil, []Check{itself("completed", "startup_failure", CheckFailure)}, CheckFailure},
		{"needs an approval", "completed", "action_required", nil, []Check{itself("waiting", "", CheckPending)}, CheckPending},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, c := newFake(t)
			f.deny(checksDenied, "checks=read")
			f.on("GET /repos/o/r/actions/runs", func(w http.ResponseWriter, r *http.Request) {
				if got := r.URL.Query().Get("head_sha"); got != "abc" {
					t.Errorf("head_sha = %q", got)
				}
				writeJSON(w, map[string]any{"workflow_runs": []any{run(9, "ci", tt.status, tt.concl)}})
			})
			jobs := []any{}
			for _, j := range tt.jobs {
				jobs = append(jobs, run(int(j.CheckRunID), j.Name, j.Status, j.Conclusion))
			}
			f.json("GET /repos/o/r/actions/runs/9/jobs", map[string]any{"jobs": jobs})
			f.json("GET /repos/o/r/commits/abc/status", map[string]any{"statuses": []any{status("ext", "success")}})
			got, err := c.CombinedChecks(ctx, "o/r", "abc")
			if err != nil {
				t.Fatal(err)
			}
			want := append(append(slices.Clone(tt.jobs), tt.extra...), Check{Name: "ext", Status: "success", URL: "https://ext", State: CheckSuccess})
			if got.State != tt.want || !got.ActionsOnly || !slices.Equal(got.Checks, want) {
				t.Errorf("CombinedChecks = %+v\nwant %s %+v", got, tt.want, want)
			}
		})
	}
}

// Check runs refused for another reason are an error, not a reason to read
// GitHub Actions, and a refusal after that names what the token lacks.
func TestCombinedChecksRefused(t *testing.T) {
	f, c := newFake(t)
	f.on(checksDenied, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Accepted-GitHub-Permissions", "checks=read")
		w.WriteHeader(http.StatusForbidden)
		_, _ = fmt.Fprint(w, `{"message":"API rate limit exceeded"}`)
	})
	if _, err := c.CombinedChecks(ctx, "o/r", "abc"); err == nil || LacksPermission(err) || !strings.Contains(err.Error(), "check-runs") {
		t.Errorf("rate limited: %v", err)
	}
	f.deny(checksDenied, "checks=read")
	for _, accepted := range []string{"actions=read", ""} {
		f.deny("GET /repos/o/r/actions/runs", accepted)
		if _, err := c.CombinedChecks(ctx, "o/r", "abc"); !LacksPermission(err) || MissingPermission(err) != "Actions: read" {
			t.Errorf("Actions refused (%q): %v, missing %q", accepted, err, MissingPermission(err))
		}
	}
	f.json("GET /repos/o/r/actions/runs", map[string]any{"workflow_runs": []any{}})
	for _, accepted := range []string{"statuses=read", ""} {
		f.deny("GET /repos/o/r/commits/abc/status", accepted)
		if _, err := c.CombinedChecks(ctx, "o/r", "abc"); !LacksPermission(err) || MissingPermission(err) != "Commit statuses: read" {
			t.Errorf("statuses refused (%q): %v, missing %q", accepted, err, MissingPermission(err))
		}
	}
}

// Nobody can grant a permission for check runs, so a refused job log is
// about Actions.
func TestFailedLogsNamesActions(t *testing.T) {
	f, c := newFake(t)
	f.deny("GET /repos/o/r/actions/jobs/42/logs", "actions=read")
	f.deny("GET /repos/o/r/check-runs/42", "checks=read")
	if _, err := c.FailedLogs(ctx, "o/r", 42); !LacksPermission(err) || MissingPermission(err) != "Actions: read" {
		t.Errorf("FailedLogs = %v", err)
	}
}

func TestGraphQLForbidden(t *testing.T) {
	f, c := newFake(t)
	f.json("GET /repos/o/r/pulls/3", map[string]any{"number": 3, "node_id": "PR_3", "draft": true})
	f.json("POST /graphql", map[string]any{"errors": []any{map[string]any{"type": "FORBIDDEN", "message": "Resource not accessible by personal access token"}}})
	if err := c.MarkReady(ctx, "o/r", 3); !LacksPermission(err) {
		t.Errorf("MarkReady = %v", err)
	}
}

func TestMissingPermissionOfGit(t *testing.T) {
	denied := errors.New("git push: exit status 128: remote: Permission to o/r.git denied to me.\nfatal: unable to access 'https://github.com/o/r.git/': The requested URL returned error: 403")
	if !LacksPermission(denied) || MissingPermission(denied) != "Contents: read and write" {
		t.Errorf("denied push: %v, %q", LacksPermission(denied), MissingPermission(denied))
	}
	other := errors.New("git push: exit status 1: ! [remote rejected] x -> x (protected branch hook declined)")
	if LacksPermission(other) || LacksPermission(nil) {
		t.Error("a rejected push counts as a missing permission")
	}
	if got := MissingPermission(&APIError{AcceptedPermissions: "pull_requests=write,contents=read; issues=write"}); got != "Pull requests: read and write, Contents: read" {
		t.Errorf("MissingPermission = %q", got)
	}
}
