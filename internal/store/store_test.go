package store

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gustavofsantos/issues/internal/issue"
)

// Whoever used the first version keeps their issues.
func TestUpdatesAnOldDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "issues.db")
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(schema1 + `; PRAGMA user_version = 1;
		INSERT INTO issues (project, number, text, state, owner, author, created_at, moved_at)
		VALUES ('mem1', 1, 'Fix it', 'doing', 'codex', 'me', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	old.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	i, err := s.Delete("mem1", 1, issue.Me)
	if err != nil {
		t.Fatal(err)
	}
	if i, err = s.Undo(i.Change, issue.Me); err != nil || i.Title != "Fix it" || i.Owner != "codex" {
		t.Errorf("the issue is %+v, %v", i, err)
	}
}

// The commands never ask for these, so no feature would show it.
func TestAgentsDoNotDoWhatIsForAPerson(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "issues.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	i, err := s.Add("mem1", issue.Me, "Fix it")
	if err != nil {
		t.Fatal(err)
	}
	for what, do := range map[string]func() (issue.Issue, error){
		"move":   func() (issue.Issue, error) { return s.Move("mem1", 1, "codex", issue.Done) },
		"edit":   func() (issue.Issue, error) { return s.Edit("mem1", 1, "codex", "Break it") },
		"delete": func() (issue.Issue, error) { return s.Delete("mem1", 1, "codex") },
		"undo":   func() (issue.Issue, error) { return s.Undo(i.Change, "codex") },
	} {
		if _, err := do(); err == nil || !strings.Contains(err.Error(), "only a person") {
			t.Errorf("%s: err = %v", what, err)
		}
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
