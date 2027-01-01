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
	"time"

	"github.com/gustavofsantos/issues/internal/issue"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

//go:embed schema.sql
var schema string

// schemaVersion grows with each change to the schema.
const schemaVersion = 1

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

// prepare creates the tables of a new database, and refuses one that this
// version cannot read.
func prepare(db *sql.DB) error {
	// Taking a write lock here makes the exclusive lock effective right away.
	if _, err := db.Exec("BEGIN EXCLUSIVE; COMMIT"); err != nil {
		return err
	}
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	switch version {
	case schemaVersion:
		return nil
	case 0:
		_, err := db.Exec(fmt.Sprintf("BEGIN; %s; PRAGMA user_version = %d; COMMIT", schema, schemaVersion))
		return err
	}
	return errors.New("it was created by a newer i5. Update this one")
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

// Add files an issue in a project.
func (s *Store) Add(project, author, text string) (issue.Issue, error) {
	text = issue.Clean(text)
	if err := errors.Join(issue.CheckIssue(text), issue.CheckAuthor(author)); err != nil {
		return issue.Issue{}, err
	}
	if project == "" {
		return issue.Issue{}, issue.Errorf("the project is missing. Nothing was saved.")
	}
	now := time.Now()
	title, _ := issue.Split(text)
	i := issue.Issue{Project: project, Title: title, State: issue.Todo, MovedAt: now}
	err := s.db.QueryRow(`INSERT INTO issues (project, number, text, state, author, created_at, moved_at)
		SELECT ?1, coalesce(max(number), 0) + 1, ?2, 'todo', ?3, ?4, ?4 FROM issues WHERE project = ?1
		RETURNING number`, project, text, author, now.UnixMilli()).Scan(&i.Number)
	return i, err
}

// Take gives an issue to author. It fails if someone has it, even under the
// same name: two sessions of one agent are two agents.
func (s *Store) Take(project string, number int, author string) (issue.Issue, error) {
	return s.change(project, number, author, func(_ *sql.Tx, _ int64, i *issue.Issue) error {
		if i.State == issue.Doing || i.State == issue.Waiting {
			return issue.Errorf("%s is with %s, %s since %s. If that is not you, take another: i5 list todo",
				i.ID(), i.Owner, i.State, i.MovedAt.Local().Format("2006-01-02 15:04"))
		}
		i.State, i.Owner = issue.Doing, author
		return nil
	})
}

// Note adds a note to an issue. The note of a person is the answer that an
// issue waits for.
func (s *Store) Note(project string, number int, author, text string) (issue.Issue, error) {
	return s.write(project, number, author, text, false, func(i *issue.Issue) error {
		if i.State == issue.Waiting && author == issue.Me {
			i.State = issue.Doing
		}
		return nil
	})
}

// Ask adds a question to an issue, which then waits for a person. Who asks
// about an issue that nobody took, takes it.
func (s *Store) Ask(project string, number int, author, text string) (issue.Issue, error) {
	return s.write(project, number, author, text, true, func(i *issue.Issue) error {
		switch {
		case i.State == issue.Done:
			return issue.Errorf("%s is done. To work on it again: i5 take %[1]s\nNothing was saved.", i.ID())
		case i.State != issue.Todo && i.Owner != author:
			return issue.Errorf("%s is with %s, who asks the questions about it. Leave a note: i5 note %[1]s\nNothing was saved.", i.ID(), i.Owner)
		}
		i.State, i.Owner = issue.Waiting, author
		return nil
	})
}

// Finish marks an issue as done. Only a person finishes the work of others.
func (s *Store) Finish(project string, number int, author string) (issue.Issue, error) {
	return s.change(project, number, author, func(_ *sql.Tx, _ int64, i *issue.Issue) error {
		switch {
		case i.State == issue.Done:
			return nil
		case i.State != issue.Todo && i.Owner != author && author != issue.Me:
			return issue.Errorf("%s is with %s, who finishes it. Leave a note: i5 note %[1]s\nNothing was changed.", i.ID(), i.Owner)
		case i.State == issue.Todo:
			i.Owner = author
		}
		i.State = issue.Done
		return nil
	})
}

// write is a change that also adds a note.
func (s *Store) write(project string, number int, author, text string, question bool, move func(*issue.Issue) error) (issue.Issue, error) {
	text = issue.Clean(text)
	if err := issue.CheckText(text); err != nil {
		return issue.Issue{}, err
	}
	return s.change(project, number, author, func(tx *sql.Tx, seq int64, i *issue.Issue) error {
		if err := move(i); err != nil {
			return err
		}
		_, err := tx.Exec("INSERT INTO notes (issue, question, text, author, created_at) VALUES (?, ?, ?, ?, ?)",
			seq, question, text, author, time.Now().UnixMilli())
		return err
	})
}

// change runs move on an issue and saves the state and the owner that it
// leaves, all or nothing. What the issue was before stays in changes.
func (s *Store) change(project string, number int, author string, move func(*sql.Tx, int64, *issue.Issue) error) (issue.Issue, error) {
	if err := issue.CheckAuthor(author); err != nil {
		return issue.Issue{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return issue.Issue{}, err
	}
	defer tx.Rollback()
	seq, full, err := get(tx, project, number)
	if err != nil {
		return issue.Issue{}, err
	}
	before, after := full.Issue, full.Issue
	if err := move(tx, seq, &after); err != nil {
		return issue.Issue{}, err
	}
	if after != before {
		after.MovedAt = time.Now()
		if _, err := tx.Exec(`INSERT INTO changes (issue, state, owner, moved_at, author, created_at)
			VALUES (?, ?, nullif(?, ''), ?, ?, ?)`,
			seq, before.State, before.Owner, before.MovedAt.UnixMilli(), author, after.MovedAt.UnixMilli()); err != nil {
			return issue.Issue{}, err
		}
		if _, err := tx.Exec("UPDATE issues SET state = ?, owner = nullif(?, ''), moved_at = ? WHERE seq = ?",
			after.State, after.Owner, after.MovedAt.UnixMilli(), seq); err != nil {
			return issue.Issue{}, err
		}
	}
	return after, tx.Commit()
}

// Get returns an issue and its notes.
func (s *Store) Get(project string, number int) (issue.Full, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return issue.Full{}, err
	}
	defer tx.Rollback()
	seq, full, err := get(tx, project, number)
	if err != nil {
		return issue.Full{}, err
	}
	rows, err := tx.Query("SELECT question, text, author, created_at FROM notes WHERE issue = ? ORDER BY seq", seq)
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

func get(tx *sql.Tx, project string, number int) (seq int64, full issue.Full, err error) {
	var text string
	var created, moved int64
	full.Project, full.Number = project, number
	err = tx.QueryRow(`SELECT seq, text, state, coalesce(owner, ''), author, created_at, moved_at
		FROM issues WHERE project = ? AND number = ?`, project, number).
		Scan(&seq, &text, &full.State, &full.Owner, &full.Author, &created, &moved)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, full, issue.Errorf("there is no issue %s. See what is open: i5 list", full.ID())
	}
	full.Title, full.Body = issue.Split(text)
	full.CreatedAt, full.MovedAt = time.UnixMilli(created), time.UnixMilli(moved)
	return seq, full, err
}

// List returns the issues of a project, or of all of them if it is empty. An
// empty state is everything that is open. What waits for a person comes first,
// and then the oldest. Of what is done, the latest comes first.
func (s *Store) List(project string, state issue.State) ([]issue.Issue, error) {
	rows, err := s.db.Query(`SELECT project, number, text, state, coalesce(owner, ''), moved_at FROM issues
		WHERE (?1 = '' OR project = ?1) AND (state = ?2 OR (?2 = '' AND state <> 'done'))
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
		var moved int64
		if err := rows.Scan(&i.Project, &i.Number, &text, &i.State, &i.Owner, &moved); err != nil {
			return nil, err
		}
		i.Title, _ = issue.Split(text)
		i.MovedAt = time.UnixMilli(moved)
		list = append(list, i)
	}
	return list, rows.Err()
}
