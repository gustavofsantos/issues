// Package store keeps issues in SQLite and applies the rules about who can do
// what to them. Only the daemon opens it.
package store

import (
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/gustavofsantos/issues/internal/issue"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

//go:embed schema.sql
var schema1 string

//go:embed schema2.sql
var schema2 string

//go:embed schema3.sql
var schema3 string

// schemas has what each version of the database adds to the one before. The
// version of a database is how many of them it has.
var schemas = []string{schema1, schema2, schema3}

// Store is the database. Its single connection locks the file, so that no
// other program changes it behind the daemon.
type Store struct{ db *sql.DB }

// Open opens or creates the database at path, which is absolute. It fails if
// another process still holds it after a few seconds.
func Open(path string) (*Store, error) {
	// Create the file first so that it is never readable by other users.
	// SQLite gives the WAL the same permissions.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	f.Close()
	pragmas := url.Values{"_pragma": {
		"busy_timeout(5000)",
		"locking_mode(EXCLUSIVE)",
		"journal_mode(WAL)",
		"synchronous(FULL)",
		"foreign_keys(ON)",
	}}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: path, RawQuery: pragmas.Encode()}).String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := prepare(db); err != nil {
		db.Close()
		return nil, explain(path, err)
	}
	return &Store{db}, nil
}

// prepare creates the tables of a new database, updates an old one, and refuses
// one that this version cannot read.
func prepare(db *sql.DB) error {
	// Taking a write lock here makes the exclusive lock effective right away.
	if _, err := db.Exec("BEGIN EXCLUSIVE; COMMIT"); err != nil {
		return err
	}
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version < 0 || version > len(schemas) {
		return errors.New("it was created by a newer i5. Update this one")
	}
	if version == len(schemas) {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	missing := strings.Join(schemas[version:], "\n")
	if _, err := tx.Exec(fmt.Sprintf("%s; PRAGMA user_version = %d", missing, len(schemas))); err != nil {
		return err
	}
	return tx.Commit()
}

// explain says what to do about a database that did not open.
func explain(path string, err error) error {
	var failure *sqlite.Error
	if errors.As(err, &failure) {
		switch failure.Code() & 0xff { // the rest is detail about the same problem
		case sqlite3.SQLITE_BUSY, sqlite3.SQLITE_LOCKED:
			return fmt.Errorf("another program is using %s. Close it and try again", path)
		case sqlite3.SQLITE_FULL, sqlite3.SQLITE_IOERR:
			return fmt.Errorf("opening %s: %w. Check that the disk works and has free space", path, err)
		case sqlite3.SQLITE_NOTADB, sqlite3.SQLITE_CORRUPT:
			return fmt.Errorf("%s is damaged or is not a database: %w. Put a backup in its place, or move it away to start empty", path, err)
		}
	}
	return fmt.Errorf("opening %s: %w", path, err)
}

// Close releases the database.
func (s *Store) Close() error { return s.db.Close() }

// record is the latest revision of an issue, without its notes.
type record struct {
	issue.Issue
	text     string
	author   string // who filed it
	deleted  bool
	revision int
	// stands is the revision that it is equal to: the one that an undo brought
	// back, or else itself. It is 0 if the filing was undone.
	stands int
}

// Add files an issue in a project.
func (s *Store) Add(project, author, text string) (issue.Issue, error) {
	text = issue.Clean(text)
	if err := errors.Join(issue.CheckIssue(text), issue.CheckAuthor(author)); err != nil {
		return issue.Issue{}, err
	}
	if project == "" {
		return issue.Issue{}, issue.Errorf("the project is missing. Nothing was saved.")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return issue.Issue{}, err
	}
	defer tx.Rollback()
	now := time.Now()
	title, _ := issue.Split(text)
	r := record{text: text, Issue: issue.Issue{Project: project, Title: title, State: issue.Todo, CreatedAt: now, MovedAt: now}}
	var seq int64
	// The numbers of deleted issues are not used again.
	if err := tx.QueryRow(`INSERT INTO issues (project, number, revision)
		SELECT ?1, coalesce(max(number), 0) + 1, 1 FROM issues WHERE project = ?1
		RETURNING seq, number`, project).Scan(&seq, &r.Number); err != nil {
		return issue.Issue{}, err
	}
	if err := revise(tx, seq, &r, author, now); err != nil {
		return issue.Issue{}, err
	}
	return r.Issue, tx.Commit()
}

// Take gives an issue to author. It fails if someone has it, even under the
// same name: two sessions of one agent are two agents.
func (s *Store) Take(project string, number int, author string) (issue.Issue, error) {
	return s.change(project, number, author, nil, func(r *record) error {
		if r.State == issue.Doing || r.State == issue.Waiting {
			return issue.Errorf("%s is with %s, %s since %s. If that is not you, take another: i5 list todo",
				r.ID(), r.Owner, r.State, r.MovedAt.Local().Format("2006-01-02 15:04"))
		}
		r.State, r.Owner = issue.Doing, author
		return nil
	})
}

// Note adds a note to an issue. The note of a person is the answer that an
// issue waits for.
func (s *Store) Note(project string, number int, author, text string) (issue.Issue, error) {
	return s.change(project, number, author, &note{text: text}, func(r *record) error {
		if r.State == issue.Waiting && author == issue.Me {
			r.State = issue.Doing
		}
		return nil
	})
}

// Ask adds a question to an issue, which then waits for a person. Who asks
// about an issue that nobody took, takes it.
func (s *Store) Ask(project string, number int, author, text string) (issue.Issue, error) {
	return s.change(project, number, author, &note{text, true}, func(r *record) error {
		switch {
		case r.State == issue.Done:
			return issue.Errorf("%s is done. To work on it again: i5 take %[1]s\nNothing was saved.", r.ID())
		case r.State != issue.Todo && r.Owner != author:
			return issue.Errorf("%s is with %s, who asks the questions about it. Leave a note: i5 note %[1]s\nNothing was saved.", r.ID(), r.Owner)
		}
		r.State, r.Owner = issue.Waiting, author
		return nil
	})
}

// Finish marks an issue as done. Only a person finishes the work of others.
func (s *Store) Finish(project string, number int, author string) (issue.Issue, error) {
	return s.change(project, number, author, nil, func(r *record) error {
		switch {
		case r.State == issue.Done:
			return nil
		case r.State != issue.Todo && r.Owner != author && author != issue.Me:
			return issue.Errorf("%s is with %s, who finishes it. Leave a note: i5 note %[1]s\nNothing was changed.", r.ID(), r.Owner)
		case r.State == issue.Todo:
			r.Owner = author
		}
		r.State = issue.Done
		return nil
	})
}

// Move brings an issue to a state, whoever has it. In todo nobody has it
// anymore. An issue comes to waiting only with a question.
func (s *Store) Move(project string, number int, author string, to issue.State) (issue.Issue, error) {
	if err := onlyPerson(author, "moves the issues of others"); err != nil {
		return issue.Issue{}, err
	}
	switch to {
	case issue.Done:
		return s.Finish(project, number, author)
	case issue.Todo, issue.Doing:
	default:
		return issue.Issue{}, issue.Errorf("an issue moves to todo, doing or done, not to %.40q. Nothing was changed.", to)
	}
	return s.change(project, number, author, nil, func(r *record) error {
		r.State = to
		if to == issue.Todo {
			r.Owner = ""
		} else if r.Owner == "" {
			r.Owner = author
		}
		return nil
	})
}

// Edit replaces the text of an issue.
func (s *Store) Edit(project string, number int, author, text string) (issue.Issue, error) {
	text = issue.Clean(text)
	if err := errors.Join(onlyPerson(author, "edits an issue. Leave a note"), issue.CheckIssue(text)); err != nil {
		return issue.Issue{}, err
	}
	return s.change(project, number, author, nil, func(r *record) error {
		r.text = text
		r.Title, _ = issue.Split(text)
		return nil
	})
}

// Delete hides an issue from everyone. Only Undo brings it back.
func (s *Store) Delete(project string, number int, author string) (issue.Issue, error) {
	if err := onlyPerson(author, "deletes an issue"); err != nil {
		return issue.Issue{}, err
	}
	return s.change(project, number, author, nil, func(r *record) error {
		r.deleted = true
		return nil
	})
}

func onlyPerson(author, does string) error {
	if author != issue.Me {
		return issue.Errorf("only a person %s. Nothing was changed.", does)
	}
	return nil
}

// Undo makes an issue what it was before a revision that author made, and hides
// the note that came with it. It fails if something else changed the issue
// since, which would be undone too.
func (s *Store) Undo(project string, number, revision int, author string) (issue.Issue, error) {
	if err := onlyPerson(author, "undoes a change"); err != nil {
		return issue.Issue{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return issue.Issue{}, err
	}
	defer tx.Rollback()
	seq, latest, err := get(tx, project, number)
	if err != nil {
		return issue.Issue{}, err
	}
	if latest.stands < revision {
		return issue.Issue{}, issue.Errorf("that was already undone")
	}
	var by string
	var restores int // what stood before the revision, and not another undo
	err = tx.QueryRow(`SELECT r.author, coalesce(before.restores, before.revision, 0) FROM issue_revisions r
		LEFT JOIN issue_revisions before ON before.issue = r.issue AND before.revision = r.revision - 1
		WHERE r.issue = ? AND r.revision = ?`, seq, revision).Scan(&by, &restores)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return issue.Issue{}, issue.Errorf("%s has no revision %d. Nothing was undone.", latest.ID(), revision)
	case err != nil:
		return issue.Issue{}, err
	case by != author:
		return issue.Issue{}, issue.Errorf("%s made that change to %s. Nothing was undone.", by, latest.ID())
	case latest.stands != revision:
		return issue.Issue{}, issue.Errorf("%s changed again after that, so nothing was undone.", latest.ID())
	}
	// Before it was filed there is nothing to bring back, so it is deleted.
	if _, err := tx.Exec(`INSERT INTO issue_revisions (issue, revision, text, state, owner, moved_at, deleted, restores, author, created_at)
		SELECT issue, ?1, text, state, owner, moved_at, ?2 = 0, ?2, ?3, ?4
		FROM issue_revisions WHERE issue = ?5 AND revision = max(?2, 1)`,
		latest.revision+1, restores, author, time.Now().UnixMilli(), seq); err != nil {
		return issue.Issue{}, err
	}
	if _, err := tx.Exec("UPDATE issues SET revision = ? WHERE seq = ?", latest.revision+1, seq); err != nil {
		return issue.Issue{}, err
	}
	_, after, err := get(tx, project, number)
	if err != nil {
		return issue.Issue{}, err
	}
	return after.Issue, tx.Commit()
}

type note struct {
	text     string
	question bool
}

// change runs move on an issue and saves what it leaves as a new revision,
// along with a note if there is one, all or nothing.
func (s *Store) change(project string, number int, author string, added *note, move func(*record) error) (issue.Issue, error) {
	if added != nil {
		added.text = issue.Clean(added.text)
		if err := issue.CheckText(added.text); err != nil {
			return issue.Issue{}, err
		}
	}
	if err := issue.CheckAuthor(author); err != nil {
		return issue.Issue{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return issue.Issue{}, err
	}
	defer tx.Rollback()
	seq, before, err := get(tx, project, number)
	if err != nil {
		return issue.Issue{}, err
	}
	if before.deleted {
		return issue.Issue{}, missing(before.Issue)
	}
	after := before
	if err := move(&after); err != nil {
		return issue.Issue{}, err
	}
	now := time.Now()
	// The note of an agent that changes nothing else makes no revision: nobody
	// undoes it, and it must not keep a person from undoing what came before.
	var revision any
	if after != before || added != nil && author == issue.Me {
		if after.State != before.State || after.Owner != before.Owner {
			after.MovedAt = now
		}
		if err := revise(tx, seq, &after, author, now); err != nil {
			return issue.Issue{}, err
		}
		revision = after.revision
	}
	if added != nil {
		if _, err := tx.Exec("INSERT INTO notes (issue, revision, question, text, author, created_at) VALUES (?, ?, ?, ?, ?, ?)",
			seq, revision, added.question, added.text, author, now.UnixMilli()); err != nil {
			return issue.Issue{}, err
		}
	}
	return after.Issue, tx.Commit()
}

// revise saves what an issue is now as its next revision.
func revise(tx *sql.Tx, seq int64, r *record, author string, at time.Time) error {
	r.revision++
	r.stands, r.Revision = r.revision, r.revision
	if _, err := tx.Exec(`INSERT INTO issue_revisions (issue, revision, text, state, owner, moved_at, deleted, author, created_at)
		VALUES (?, ?, ?, ?, nullif(?, ''), ?, ?, ?, ?)`,
		seq, r.revision, r.text, r.State, r.Owner, r.MovedAt.UnixMilli(), r.deleted, author, at.UnixMilli()); err != nil {
		return err
	}
	_, err := tx.Exec("UPDATE issues SET revision = ? WHERE seq = ?", r.revision, seq)
	return err
}

// Get returns an issue and its notes.
func (s *Store) Get(project string, number int) (issue.Full, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return issue.Full{}, err
	}
	defer tx.Rollback()
	seq, r, err := get(tx, project, number)
	if err != nil {
		return issue.Full{}, err
	}
	if r.deleted {
		return issue.Full{}, missing(r.Issue)
	}
	full := issue.Full{Issue: r.Issue, Author: r.author}
	_, full.Body = issue.Split(r.text)
	rows, err := tx.Query("SELECT question, text, author, created_at FROM current_notes WHERE issue = ? ORDER BY seq", seq)
	if err != nil {
		return issue.Full{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var n issue.Note
		var created int64
		if err := rows.Scan(&n.Question, &n.Text, &n.Author, &created); err != nil {
			return issue.Full{}, err
		}
		n.CreatedAt = time.UnixMilli(created)
		full.Notes = append(full.Notes, n)
	}
	return full, rows.Err()
}

// get also returns an issue that was deleted.
func get(tx *sql.Tx, project string, number int) (seq int64, r record, err error) {
	var created, moved int64
	r.Project, r.Number = project, number
	err = tx.QueryRow(`SELECT seq, text, state, coalesce(owner, ''), author, created_at, moved_at, deleted,
		revision, coalesce(restores, revision) FROM latest_issues WHERE project = ? AND number = ?`, project, number).
		Scan(&seq, &r.text, &r.State, &r.Owner, &r.author, &created, &moved, &r.deleted, &r.revision, &r.stands)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, r, missing(r.Issue)
	}
	r.Title, _ = issue.Split(r.text)
	r.CreatedAt, r.MovedAt = time.UnixMilli(created), time.UnixMilli(moved)
	return seq, r, err
}

func missing(i issue.Issue) error {
	return issue.Errorf("there is no issue %s. See what is open: i5 list", i.ID())
}

// List returns the issues of a project, or of all of them if it is empty. An
// empty state is everything that is open. What waits for a person comes first,
// and then the oldest. Of what is done, the latest comes first.
func (s *Store) List(project string, state issue.State) ([]issue.Issue, error) {
	rows, err := s.db.Query(`SELECT project, number, text, state, coalesce(owner, ''), created_at, moved_at FROM latest_issues
		WHERE NOT deleted AND (?1 = '' OR project = ?1) AND (state = ?2 OR (?2 = '' AND state <> 'done'))
		ORDER BY CASE state WHEN 'waiting' THEN 0 WHEN 'doing' THEN 1 ELSE 2 END,
			CASE state WHEN 'done' THEN -moved_at END, seq`, project, state)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []issue.Issue{}
	for rows.Next() {
		var i issue.Issue
		var text string
		var created, moved int64
		if err := rows.Scan(&i.Project, &i.Number, &text, &i.State, &i.Owner, &created, &moved); err != nil {
			return nil, err
		}
		i.Title, _ = issue.Split(text)
		i.CreatedAt, i.MovedAt = time.UnixMilli(created), time.UnixMilli(moved)
		list = append(list, i)
	}
	return list, rows.Err()
}
