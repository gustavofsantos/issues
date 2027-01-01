package store

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/gustavofsantos/issues/internal/issue"
)

// The interface will undo changes, so what an issue was must be kept from the
// first version on.
func TestChangesKeepWhatItWas(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "issues.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Add("mem1", issue.Me, "Fix it"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Take("mem1", 1, "codex"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Finish("mem1", 1, issue.Me); err != nil {
		t.Fatal(err)
	}
	var was string
	if err := s.db.QueryRow(`SELECT group_concat(state || ' ' || coalesce(owner, '-') || ' by ' || author, ', ' ORDER BY seq)
		FROM changes`).Scan(&was); err != nil {
		t.Fatal(err)
	}
	if want := "todo - by codex, doing codex by me"; was != want {
		t.Errorf("changes = %q, want %q", was, want)
	}
}

func TestRefusesANewerDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "issues.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("PRAGMA user_version = 99"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := Open(path); err == nil || !strings.Contains(err.Error(), "Update this one") {
		t.Errorf("err = %v", err)
	}
}
