package cursor

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/s1n7ax/sprintmind/internal/domain"
	"github.com/s1n7ax/sprintmind/internal/store"
)

// newService returns a Service on a fake Cursor: keys maps each good key to
// Cursor's answer about its repositories.
func newService(t *testing.T, keys map[string]string) *Service {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key, pass, _ := r.BasicAuth()
		repos, ok := keys[key]
		if !ok || pass != "" {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"code":"error","message":"Invalid User API Key"}`)
			return
		}
		switch r.URL.Path {
		case "/v1/me":
			fmt.Fprintf(w, `{"apiKeyName":"name of %s"}`, key)
		case "/v1/repositories":
			if repos == "" {
				w.WriteHeader(http.StatusTooManyRequests)
			}
			fmt.Fprint(w, repos)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(api.Close)
	return &Service{St: st, APIURL: api.URL}
}

func TestSaveAddsAccounts(t *testing.T) {
	s := newService(t, map[string]string{"k1": `{"items":[{"url":"https://github.com/o/a"}]}`, "k2": `{"items":[]}`, "k3": ""})
	for i, tc := range []struct {
		key, label, want string
		repos            int
	}{
		{" k1\n", "", "name of k1", 1},
		{"k2", "Second", "Second", 0},
		{"k3", "", "name of k3", domain.ReposUnknown},
	} {
		a, err := s.Save(t.Context(), 0, tc.label, tc.key)
		if err != nil {
			t.Fatalf("%q: %v", tc.key, err)
		}
		if a.Kind != domain.AccountCursor || a.Label != tc.want || a.Repos != tc.repos || a.Priority != i {
			t.Errorf("%q: account = %+v", tc.key, a)
		}
		if got, _ := s.St.AccountToken(t.Context(), a.ID); got != strings.TrimSpace(tc.key) {
			t.Errorf("stored key = %q", got)
		}
	}
}

func TestSaveRefuses(t *testing.T) {
	s := newService(t, map[string]string{"k1": `{}`})
	if _, err := s.Save(t.Context(), 0, "First", "k1"); err != nil {
		t.Fatal(err)
	}
	down := &Service{St: s.St, APIURL: "http://127.0.0.1:1"}
	for _, tc := range []struct {
		s         *Service
		key, want string
	}{
		{s, " ", "paste a Cursor API key"},
		{s, "two words", "not a Cursor API key"},
		{s, "k1", "already added as “First”"},
		{s, "wrong", "Cursor rejects it (Invalid User API Key)"},
		{down, "k2", "could not be checked"},
	} {
		_, err := tc.s.Save(t.Context(), 0, "", tc.key)
		if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: %v, want %q", tc.key, err, tc.want)
		}
	}
	if accs, _ := s.St.Accounts(t.Context()); len(accs) != 1 {
		t.Fatalf("a refused key was saved: %+v", accs)
	}
}

// Replacing a key keeps the account and clears what the old key ran into.
func TestSaveReplacesKey(t *testing.T) {
	s := newService(t, map[string]string{"k1": `{}`, "k2": `{"items":[{},{}]}`})
	a, err := s.Save(t.Context(), 0, "Mine", "k1")
	if err != nil {
		t.Fatal(err)
	}
	till := time.Now().Add(time.Hour)
	a.ExhaustedTill = &till
	if err := s.St.UpdateAccount(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	if err := s.St.MarkAccountNeedsSignIn(t.Context(), a.ID); err != nil {
		t.Fatal(err)
	}
	got, err := s.Save(t.Context(), a.ID, "", "k2")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != a.ID || got.Label != "Mine" || got.ExhaustedTill != nil || got.NeedsSignIn || got.Repos != 2 {
		t.Fatalf("account = %+v", got)
	}

	claude, err := s.St.CreateAccount(t.Context(), domain.Account{Label: "Max"}, "tok")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save(t.Context(), claude.ID, "", "k1"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a Claude account got a Cursor key: %v", err)
	}
}

func TestRecheck(t *testing.T) {
	keys := map[string]string{"k1": `{}`}
	s := newService(t, keys)
	a, err := s.Save(t.Context(), 0, "", "k1")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Recheck(t.Context(), a.ID); err != nil {
		t.Fatal(err)
	}
	delete(keys, "k1")
	if err := s.Recheck(t.Context(), a.ID); !errors.Is(err, ErrRejected) {
		t.Fatalf("err = %v", err)
	}
	if a, _ = s.St.Account(t.Context(), a.ID); !a.NeedsSignIn {
		t.Fatal("the account is not marked")
	}
}
