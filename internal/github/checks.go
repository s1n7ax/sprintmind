package github

import (
	"context"
	"fmt"
	"net/http"
)

// CheckState is the overall CI result of a commit.
type CheckState string

const (
	CheckPending CheckState = "pending"
	CheckSuccess CheckState = "success"
	CheckFailure CheckState = "failure"
)

// Check is one check run or commit status.
type Check struct {
	Name string `json:"name"`
	// Status is queued | in_progress | completed (check runs) or
	// pending | success | failure | error (commit statuses).
	Status string `json:"status"`
	// Conclusion is set on completed check runs: success, failure, neutral,
	// cancelled, skipped, timed_out, action_required, stale, startup_failure.
	Conclusion string     `json:"conclusion,omitempty"`
	URL        string     `json:"url,omitempty"`
	CheckRunID int64      `json:"checkRunId,omitempty"` // 0 for commit statuses
	State      CheckState `json:"state"`
}

// Checks is the combined CI picture of one commit.
type Checks struct {
	SHA    string     `json:"sha"`
	State  CheckState `json:"state"`
	Checks []Check    `json:"checks"`
	// ActionsOnly is true when the token may not read check runs: Checks
	// then holds GitHub Actions jobs and commit statuses, and the checks of
	// other services are missing.
	ActionsOnly bool `json:"actionsOnly,omitempty"`
}

type checkRun struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	HTMLURL    string `json:"html_url"`
	DetailsURL string `json:"details_url"`
	Output     struct {
		Title   string `json:"title"`
		Summary string `json:"summary"`
		Text    string `json:"text"`
	} `json:"output"`
}

type checkRunPage struct {
	TotalCount int        `json:"total_count"`
	CheckRuns  []checkRun `json:"check_runs"`
}

type commitStatus struct {
	Context   string `json:"context"`
	State     string `json:"state"`
	TargetURL string `json:"target_url"`
}

// CombinedChecks merges the latest check runs and commit statuses of sha.
//
// The overall state is failure when any check failed, else pending when any
// is still running, else success. A commit with no checks at all is pending
// (CI may not have registered yet); callers decide how long to wait.
//
// GitHub has no permission for check runs on fine-grained tokens, so it
// refuses them on a private repository. The GitHub Actions jobs then stand in
// for them, and ActionsOnly is set.
func (c *Client) CombinedChecks(ctx context.Context, repo, sha string) (Checks, error) {
	p, err := repoPath(repo)
	if err != nil {
		return Checks{}, err
	}
	out := Checks{SHA: sha}
	out.Checks, err = c.checkRuns(ctx, repo, sha)
	if LacksPermission(err) {
		out.ActionsOnly = true
		out.Checks, err = c.actionsChecks(ctx, repo, sha)
	}
	if err != nil {
		return Checks{}, err
	}
	var combined struct {
		Statuses []commitStatus `json:"statuses"`
	}
	if _, err := c.do(ctx, http.MethodGet, fmt.Sprintf("%s/commits/%s/status?per_page=100", p, sha), nil, &combined); err != nil {
		return Checks{}, fmt.Errorf("statuses of %s@%s: %w", repo, sha, err)
	}
	for _, s := range combined.Statuses {
		out.Checks = append(out.Checks, Check{
			Name: s.Context, Status: s.State, URL: s.TargetURL, State: statusState(s.State),
		})
	}
	out.State = overall(out.Checks)
	return out, nil
}

// checkRuns lists the latest check runs of sha.
func (c *Client) checkRuns(ctx context.Context, repo, sha string) ([]Check, error) {
	p, err := repoPath(repo)
	if err != nil {
		return nil, err
	}
	out := []Check{}
	path := fmt.Sprintf("%s/commits/%s/check-runs?filter=latest&per_page=100", p, sha)
	for i := 0; path != "" && i < maxPages; i++ {
		var page checkRunPage
		next, err := c.do(ctx, http.MethodGet, path, nil, &page)
		if err != nil {
			return nil, fmt.Errorf("check runs of %s@%s: %w", repo, sha, err)
		}
		for _, r := range page.CheckRuns {
			out = append(out, newCheck(r.ID, r.Name, r.Status, r.Conclusion, r.HTMLURL))
		}
		path = next
	}
	return out, nil
}

// actionsChecks reads the check runs GitHub Actions made on sha from its
// workflow runs; a job's id is its check run id. A workflow run is a check
// itself while its jobs do not tell its state: it has none (it is queued,
// waits for an approval, or could not start), or it goes on after the jobs
// so far (one that needs others may not be listed yet).
func (c *Client) actionsChecks(ctx context.Context, repo, sha string) ([]Check, error) {
	runs, err := c.commitRuns(ctx, repo, sha)
	if err != nil {
		return nil, err
	}
	out := []Check{}
	for _, r := range runs {
		jobs, err := c.RunJobs(ctx, repo, r.ID)
		if err != nil {
			return nil, err
		}
		pending := false
		for _, j := range jobs {
			ch := newCheck(j.ID, j.Name, j.Status, j.Conclusion, j.HTMLURL)
			pending = pending || ch.State == CheckPending
			out = append(out, ch)
		}
		if len(jobs) == 0 || (r.Status != "completed" && !pending) {
			out = append(out, runCheck(r))
		}
	}
	return out, nil
}

// runCheck is a workflow run as a check. One that needs an approval waits
// for a person, so it is pending, not failed.
func runCheck(r WorkflowRun) Check {
	if r.Conclusion == "action_required" {
		return newCheck(0, r.Name, "waiting", "", r.HTMLURL)
	}
	return newCheck(0, r.Name, r.Status, r.Conclusion, r.HTMLURL)
}

// newCheck is a check run, a job or (with id 0) a workflow run as a Check.
func newCheck(id int64, name, status, conclusion, url string) Check {
	return Check{Name: name, Status: status, Conclusion: conclusion, URL: url, CheckRunID: id, State: runState(status, conclusion)}
}

func runState(status, conclusion string) CheckState {
	if status != "completed" {
		return CheckPending
	}
	switch conclusion {
	case "success", "neutral", "skipped":
		return CheckSuccess
	case "":
		return CheckPending
	default: // failure, cancelled, timed_out, action_required, stale, startup_failure
		return CheckFailure
	}
}

func statusState(state string) CheckState {
	switch state {
	case "success":
		return CheckSuccess
	case "failure", "error":
		return CheckFailure
	default:
		return CheckPending
	}
}

func overall(checks []Check) CheckState {
	if len(checks) == 0 {
		return CheckPending
	}
	state := CheckSuccess
	for _, ch := range checks {
		switch ch.State {
		case CheckFailure:
			return CheckFailure
		case CheckPending:
			state = CheckPending
		}
	}
	return state
}
