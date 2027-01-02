// Package issue says what an issue is and what text it accepts.
package issue

import (
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

const (
	// MaxTitle is the size limit of the first line, in characters. A list
	// shows one issue per line.
	MaxTitle = 120
	// MaxText is the size limit of an issue or a note, in bytes.
	MaxText = 64 << 10
	// MaxAuthor is the size limit of the name of an author, in bytes.
	MaxAuthor = 32
)

// Me is the author of what a person writes.
const Me = "me"

// State is where an issue is on its way to being finished.
type State string

const (
	Todo    State = "todo"
	Doing   State = "doing"
	Waiting State = "waiting" // for the answer of a person
	Done    State = "done"
)

// Issue is one thing to do. Only an issue in Todo has no owner.
type Issue struct {
	Project string `json:"project"`
	Number  int    `json:"number"` // counts from 1 in each project
	Title   string `json:"title"`  // the first line of the text
	State   State  `json:"state"`
	Owner   string `json:"owner,omitempty"` // who took it, or finished it
	// CreatedAt is the order of the issues in a state, from the oldest.
	CreatedAt time.Time `json:"created_at"`
	MovedAt   time.Time `json:"moved_at"` // when it came to this state
	// Change is what undoes the change that an answer is about, and is missing
	// when nothing changed.
	Change int64 `json:"change,omitempty"`
}

// ID names the issue from anywhere, such as mem1/14.
func (i Issue) ID() string { return ID(i.Project, i.Number) }

// ID names an issue from anywhere, such as mem1/14.
func ID(project string, number int) string { return fmt.Sprintf("%s/%d", project, number) }

// Full is an issue with everything that was written about it.
type Full struct {
	Issue
	Body   string `json:"body,omitempty"` // the text after the title
	Author string `json:"author"`
	Notes  []Note `json:"notes"` // the oldest first
}

// Note is something that was added to an issue after it was filed.
type Note struct {
	Question  bool      `json:"question,omitempty"`
	Text      string    `json:"text"`
	Author    string    `json:"author"`
	CreatedAt time.Time `json:"created_at"`
}

// Error is a request that breaks a rule. It says what to do next.
type Error struct{ msg string }

func (e *Error) Error() string { return e.msg }

// Errorf returns an *Error.
func Errorf(format string, args ...any) error {
	return &Error{fmt.Sprintf(format, args...)}
}

// Clean returns text as it is saved. What comes from a pipe can be the output
// of any program, so colors and other control characters are removed instead of
// refused: they would run in the terminal of whoever reads the issue.
func Clean(text string) string {
	text = ansi.Strip(strings.ToValidUTF8(text, "\uFFFD"))
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text)
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, text)
	lines := strings.Split(text, "\n")
	for i := range lines {
		lines[i] = strings.TrimRightFunc(lines[i], unicode.IsSpace)
	}
	return strings.Trim(strings.Join(lines, "\n"), "\n")
}

// Split separates the title, the first line of a clean text, from the body.
func Split(text string) (title, body string) {
	title, body, _ = strings.Cut(text, "\n")
	// A list separates its columns with tabs.
	return strings.Join(strings.Fields(title), " "), strings.Trim(body, "\n")
}

// CheckText refuses a clean text that cannot be a note.
func CheckText(text string) error {
	switch {
	case !visible(text):
		return Errorf("the text is missing, because stdin is empty. Nothing was saved.")
	case len(text) > MaxText:
		return Errorf("the text has more than %d KiB. Keep the part that matters, for example with: tail -20\nNothing was saved.", MaxText>>10)
	}
	return nil
}

// CheckIssue refuses a clean text that cannot be an issue.
func CheckIssue(text string) error {
	if err := CheckText(text); err != nil {
		return err
	}
	title, _ := Split(text)
	if !visible(title) {
		return Errorf("the first line is the title, and it has nothing to read. Nothing was saved.")
	}
	if n := utf8.RuneCountInString(title); n > MaxTitle {
		return Errorf("the first line is the title, and it has %d characters; the limit is %d. Write a short title and the rest from the second line on. Nothing was saved.", n, MaxTitle)
	}
	return nil
}

// CheckAuthor refuses a name that does not fit in a column of a list.
func CheckAuthor(name string) error {
	if name == "" || len(name) > MaxAuthor || strings.Trim(name, "abcdefghijklmnopqrstuvwxyz0123456789-.") != "" {
		return Errorf("%.40q is not the name of an author, such as claude-code. Nothing was saved.", name)
	}
	return nil
}

func visible(text string) bool {
	return strings.ContainsFunc(text, func(r rune) bool { return r != ' ' && unicode.IsPrint(r) })
}
