// Package cursor checks and keeps the Cursor API keys that Pi runs on Cursor
// use. A key is an account of kind cursor; the run gets it in its
// environment, because the pi-cursor-sdk extension needs the key itself.
package cursor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/s1n7ax/sprintmind/internal/domain"
	"github.com/s1n7ax/sprintmind/internal/store"
)

// ErrRejected is returned for an account whose key Cursor rejects: runs skip
// it until the user replaces the key.
var ErrRejected = errors.New("this API key is rejected by Cursor: replace it in Settings")

// ErrInvalid matches the errors of a key that was not saved; their text says
// what to do.
var ErrInvalid = errors.New("invalid Cursor key")

// invalidError is an ErrInvalid whose text is the sentence the user sees.
type invalidError string

func (e invalidError) Error() string { return string(e) }

// Is makes errors.Is(err, ErrInvalid) match.
func (e invalidError) Is(target error) bool { return target == ErrInvalid }

const (
	// checkTimeout bounds the call that checks a key.
	checkTimeout = 20 * time.Second
	// reposTimeout bounds the call that lists a key's repositories, which
	// Cursor says can take tens of seconds.
	reposTimeout = 45 * time.Second
)

// Service checks keys with Cursor and stores them.
type Service struct {
	St *store.Store
	// APIURL is Cursor's API (config.CursorAPIURL).
	APIURL string
	// HTTP is the client used; nil means http.DefaultClient.
	HTTP *http.Client
}

// Save checks key with Cursor and stores it: as a new account named label
// (or as Cursor names the key), or as the new key of account id when id is
// not 0. A key Cursor rejects, or that cannot be checked, is not saved.
func (s *Service) Save(ctx context.Context, id int64, label, key string) (domain.Account, error) {
	key, label = strings.TrimSpace(key), strings.TrimSpace(label)
	if key == "" {
		return domain.Account{}, invalidError("paste a Cursor API key")
	}
	if strings.ContainsFunc(key, func(r rune) bool { return r <= ' ' || r >= 0x7f }) {
		return domain.Account{}, invalidError("that is not a Cursor API key: it has spaces or unusual characters in it")
	}
	accs, err := s.St.AccountsOf(ctx, domain.AccountCursor)
	if err != nil {
		return domain.Account{}, err
	}
	prio := 0
	for _, a := range accs {
		prio = max(prio, a.Priority+1)
		tok, err := s.St.AccountToken(ctx, a.ID)
		if err != nil {
			return domain.Account{}, err
		}
		if tok == key && a.ID != id {
			return domain.Account{}, invalidError("this key is already added as “" + a.Label + "”")
		}
	}
	var old domain.Account
	if id != 0 {
		if old, err = s.account(ctx, id); err != nil {
			return domain.Account{}, err
		}
	}
	name, err := s.check(ctx, key)
	if errors.Is(err, ErrRejected) {
		return domain.Account{}, invalidError(fmt.Sprintf("the key was not saved: Cursor rejects it (%s). Copy it again, or create a new one in Cursor's dashboard.",
			strings.TrimPrefix(err.Error(), ErrRejected.Error()+": ")))
	}
	if err != nil {
		return domain.Account{}, invalidError("the key was not saved, because it could not be checked with Cursor: " + err.Error())
	}
	repos := s.repos(ctx, key)
	// The key is good: a phone that drops the request must not lose it.
	ctx = context.WithoutCancel(ctx)
	if id != 0 {
		if err := s.St.SetAccountToken(ctx, id, key); err != nil {
			return domain.Account{}, err
		}
		// The new key has limits of its own.
		old.ExhaustedTill, old.Warning, old.Utilization, old.Repos = nil, false, 0, repos
		if err := s.St.UpdateAccount(ctx, old); err != nil {
			return domain.Account{}, err
		}
		return s.St.Account(ctx, id)
	}
	if label == "" {
		label = name
	}
	if label == "" {
		label = "Cursor"
	}
	return s.St.CreateAccount(ctx, domain.Account{Kind: domain.AccountCursor, Label: label, Priority: prio, Repos: repos}, key)
}

// Recheck asks Cursor about an account's key again: ErrRejected (and the
// account marked, so runs skip it) when Cursor rejects it, nil when the key
// is good.
func (s *Service) Recheck(ctx context.Context, id int64) error {
	if _, err := s.account(ctx, id); err != nil {
		return err
	}
	key, err := s.St.AccountToken(ctx, id)
	if err != nil {
		return err
	}
	_, err = s.check(ctx, key)
	if errors.Is(err, ErrRejected) {
		if err := s.St.MarkAccountNeedsSignIn(context.WithoutCancel(ctx), id); err != nil {
			return err
		}
	}
	return err
}

func (s *Service) account(ctx context.Context, id int64) (domain.Account, error) {
	a, err := s.St.Account(ctx, id)
	if err == nil && a.Kind != domain.AccountCursor {
		err = invalidError(fmt.Sprintf("“%s” is not a Cursor account", a.Label))
	}
	return a, err
}

// check returns the name Cursor gives key, or ErrRejected.
func (s *Service) check(ctx context.Context, key string) (name string, err error) {
	var me struct {
		Name string `json:"apiKeyName"`
	}
	err = s.get(ctx, checkTimeout, "/v1/me", key, &me)
	return me.Name, err
}

// repos counts the GitHub repositories key reaches through Cursor's cloud
// agents; domain.ReposUnknown when Cursor does not say. Cursor answers with
// an empty list for service account keys, whatever they reach.
func (s *Service) repos(ctx context.Context, key string) int {
	var list struct {
		Items []json.RawMessage `json:"items"`
	}
	if err := s.get(ctx, reposTimeout, "/v1/repositories", key, &list); err != nil {
		return domain.ReposUnknown
	}
	return len(list.Items)
}

func (s *Service) get(ctx context.Context, timeout time.Duration, path, key string, out any) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.APIURL+path, nil)
	if err != nil {
		return err
	}
	req.SetBasicAuth(key, "")
	client := s.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return fmt.Errorf("%w: %s", ErrRejected, reason(res))
	case res.StatusCode != http.StatusOK:
		return fmt.Errorf("unexpected answer from Cursor: %s", res.Status)
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(out); err != nil {
		return fmt.Errorf("read Cursor's answer: %w", err)
	}
	return nil
}

// reason is what Cursor said in a refused answer, or its status.
func reason(res *http.Response) string {
	var body struct {
		Message string `json:"message"`
		Error   struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	// The two shapes are alternatives, and a string "error" fails to decode
	// after Message was read.
	_ = json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&body)
	for _, m := range []string{body.Message, body.Error.Message} {
		if m = strings.TrimSpace(m); m != "" {
			return strings.TrimSuffix(m, ".")
		}
	}
	return res.Status
}
