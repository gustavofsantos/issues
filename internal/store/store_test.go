package store

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gustavofsantos/issues/internal/issue"
)

// create makes a database as an old version left it.
func create(t *testing.T, statements string) *Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "issues.db")
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(statements); err != nil {
		t.Fatal(err)
	}
	old.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// history has a line for each revision of an issue, and then for each note.
func history(t *testing.T, s *Store, number int) string {
	t.Helper()
	var all string
	if err := s.db.QueryRow(`SELECT group_concat(line, char(10)) FROM (
		SELECT concat_ws(' ', r.revision, r.author, r.created_at, r.state, r.owner, r.moved_at, r.text, iif(r.deleted, 'deleted', NULL)) AS line
		FROM issue_revisions r JOIN issues i ON i.seq = r.issue WHERE i.number = ?1
		UNION ALL
		SELECT concat_ws(' ', 'note', n.revision, n.author, n.created_at, n.text)
		FROM notes n JOIN issues i ON i.seq = n.issue WHERE i.number = ?1)`, number).Scan(&all); err != nil {
		t.Fatal(err)
	}
	return all
}

// Whoever used the first version keeps their issues. It did not save the filing
// of an issue as a change.
func TestUpdatesVersion1(t *testing.T) {
	s := create(t, schema1+`; PRAGMA user_version = 1;
		INSERT INTO issues VALUES (1, 'mem1', 1, 'Fix it', 'done', 'codex', 'me', 10, 30), (2, 'mem1', 2, 'Sort', 'todo', NULL, 'me', 11, 11);
		INSERT INTO changes VALUES (1, 1, NULL, 'todo', NULL, 10, 'codex', 20), (2, 1, NULL, 'doing', 'codex', 20, 'codex', 30);
		INSERT INTO notes VALUES (1, 1, 0, 'It was the path', 'codex', 25)`)
	want := "1 me 10 todo 10 Fix it\n2 codex 20 doing codex 20 Fix it\n3 codex 30 done codex 30 Fix it\nnote codex 25 It was the path"
	if got := history(t, s, 1); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	if got, want := history(t, s, 2), "1 me 11 todo 11 Sort"; got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// The first issue was filed, edited, taken, moved and put back, edited again and
// answered. The filing of the second was undone. The third was deleted.
func TestUpdatesVersion2(t *testing.T) {
	s := create(t, schema1+schema2+`; PRAGMA user_version = 2;
		INSERT INTO issues VALUES (1, 'mem1', 1, 'Third', 'doing', 'codex', 'me', 10, 60, 0),
			(2, 'mem1', 2, 'Oops', 'todo', NULL, 'me', 11, 11, 1), (3, 'mem1', 3, 'Old', 'todo', NULL, 'me', 12, 12, 1);
		INSERT INTO notes VALUES (1, 1, 1, 'Which?', 'codex', 55), (2, 1, 0, 'This', 'me', 60), (3, 1, 0, 'Thanks', 'codex', 70);
		INSERT INTO changes (seq, issue, text, state, owner, moved_at, author, created_at, deleted, note, undone) VALUES
			(1, 1, NULL, 'todo', NULL, 10, 'me', 10, 1, NULL, 0),
			(2, 2, NULL, 'todo', NULL, 11, 'me', 11, 1, NULL, 1),
			(3, 3, NULL, 'todo', NULL, 12, 'me', 12, 1, NULL, 0),
			(4, 1, 'First', 'todo', NULL, 10, 'me', 20, 0, NULL, 0),
			(5, 1, NULL, 'todo', NULL, 10, 'codex', 30, 0, NULL, 0),
			(6, 1, NULL, 'doing', 'codex', 30, 'me', 40, 0, NULL, 1),
			(7, 1, 'Second', 'doing', 'codex', 30, 'me', 50, 0, NULL, 0),
			(8, 1, NULL, 'doing', 'codex', 30, 'codex', 55, 0, 1, 0),
			(9, 1, NULL, 'waiting', 'codex', 55, 'me', 60, 0, 2, 0),
			(10, 3, NULL, 'todo', NULL, 12, 'me', 80, 0, NULL, 0)`)
	for number, want := range map[int]string{
		1: `1 me 10 todo 10 First
2 me 20 todo 10 Second
3 codex 30 doing codex 30 Second
4 me 50 doing codex 30 Third
5 codex 55 waiting codex 55 Third
6 me 60 doing codex 60 Third
note 5 codex 55 Which?
note 6 me 60 This
note codex 70 Thanks`,
		2: "1 me 11 todo 11 Oops deleted",
		3: "1 me 12 todo 12 Old\n2 me 80 todo 12 Old deleted",
	} {
		if got := history(t, s, number); got != want {
			t.Errorf("issue %d has:\n%s\nwant:\n%s", number, got, want)
		}
	}
	// What was done before the update can still be undone.
	if i, err := s.Undo("mem1", 1, 6, issue.Me); err != nil || i.State != issue.Waiting {
		t.Errorf("the issue is %+v, %v", i, err)
	}
	if full, err := s.Get("mem1", 1); err != nil || len(full.Notes) != 2 {
		t.Errorf("the notes are %+v, %v", full.Notes, err)
	}
	if i, err := s.Add("mem1", issue.Me, "New"); err != nil || i.Number != 4 {
		t.Errorf("the new issue is %+v, %v", i, err)
	}
}

// No command tries this. It is what a defect could do.
func TestNothingSavedIsLost(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "issues.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Add("mem1", issue.Me, "Fix it"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Note("mem1", 1, issue.Me, "Soon"); err != nil {
		t.Fatal(err)
	}
	before := history(t, s, 1)
	for _, defect := range []string{
		"UPDATE issue_revisions SET text = 'x'",
		"DELETE FROM issue_revisions WHERE revision = 2",
		"INSERT OR REPLACE INTO issue_revisions SELECT * FROM issue_revisions WHERE revision = 1",
		"UPDATE notes SET text = 'x'",
		"DELETE FROM notes",
		"UPDATE issues SET revision = 9",
		"DELETE FROM issues",
	} {
		if _, err := s.db.Exec(defect); err == nil {
			t.Errorf("it accepts: %s", defect)
		}
	}
	if after := history(t, s, 1); after != before {
		t.Errorf("it was:\n%s\nand is:\n%s", before, after)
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
		"undo":   func() (issue.Issue, error) { return s.Undo("mem1", 1, i.Revision, "codex") },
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
