package github

import (
	"errors"
	"net/http"
	"strings"
)

// LacksPermission reports whether GitHub refused the request because the
// token lacks a permission: a 403 that says the resource is not accessible
// to the token, or that lists the permissions the endpoint takes, or git's
// own words for it. A 403 for a rate limit is not one, whatever headers it
// carries.
func LacksPermission(err error) bool {
	if err == nil {
		return false
	}
	var ae *APIError
	if !errors.As(err, &ae) {
		return gitDenied(err)
	}
	if ae.StatusCode != http.StatusForbidden {
		return false
	}
	msg := strings.ToLower(ae.Message)
	if strings.Contains(msg, "rate limit") {
		return false
	}
	return ae.AcceptedPermissions != "" || strings.Contains(msg, "not accessible by")
}

// gitDenied reports whether err is git's error for a token that may not
// read or write the repository's contents.
func gitDenied(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "returned error: 403") &&
		(strings.Contains(msg, "access to repository not granted") || strings.Contains(msg, "denied to "))
}

// permissionNames are GitHub's names, on a fine-grained token's page, of the
// permissions the app uses, by their names in AcceptedPermissions.
var permissionNames = map[string]string{
	"actions":       "Actions",
	"contents":      "Contents",
	"issues":        "Issues",
	"metadata":      "Metadata",
	"pull_requests": "Pull requests",
	"statuses":      "Commit statuses",
}

// MissingPermission names the permission a token lacks, as on the token's
// page on GitHub ("Actions: read"), for an error LacksPermission accepts;
// "" when GitHub does not say which one.
func MissingPermission(err error) string {
	var ae *APIError
	if !errors.As(err, &ae) {
		return "Contents: read and write"
	}
	// Any one of the lists is enough; the first is as good as the others.
	list, _, _ := strings.Cut(ae.AcceptedPermissions, ";")
	var out []string
	for _, p := range strings.Split(list, ",") {
		key, level, _ := strings.Cut(strings.TrimSpace(p), "=")
		if key == "" {
			continue
		}
		name := permissionNames[key]
		if name == "" {
			name = strings.ReplaceAll(key, "_", " ")
		}
		if level == "write" {
			level = "read and write"
		}
		out = append(out, name+": "+level)
	}
	switch {
	case len(out) > 0:
		return strings.Join(out, ", ")
	case strings.Contains(ae.Path, "/actions/"):
		return "Actions: read"
	case strings.Contains(ae.Path, "/commits/") && strings.HasSuffix(ae.Path, "/status"):
		return "Commit statuses: read"
	}
	return ""
}
