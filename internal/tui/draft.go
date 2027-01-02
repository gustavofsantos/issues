package tui

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/gustavofsantos/issues/internal/issue"
)

// draft is the text of an issue in the editor of the person. It stays in its
// file until the daemon accepts it, so that nothing written is lost.
type draft struct {
	issue issue.Issue
	text  string // before the editor
	path  string
}

type (
	drafted struct {
		draft  draft
		editor []string
		err    error
	}
	edited struct {
		draft draft
		err   error
	}
)

// draft writes the file, unless one was left there by an edit that was not
// saved.
func (a *app) draft(i issue.Issue) tea.Cmd {
	a.busy = true
	return func() tea.Msg {
		command, err := editor()
		if err != nil {
			return drafted{err: err}
		}
		full, err := a.client.Get(i.Project, i.Number)
		if err != nil {
			return drafted{err: err}
		}
		dir := filepath.Join(a.dir, "drafts")
		d := draft{i, full.Title + "\n", filepath.Join(dir, fmt.Sprintf("%s-%d.md", i.Project, i.Number))}
		if full.Body != "" {
			d.text += "\n" + full.Body + "\n"
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return drafted{err: err}
		}
		f, err := os.OpenFile(d.path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if errors.Is(err, os.ErrExist) {
			return drafted{draft: d, editor: command}
		}
		if err == nil {
			_, err = f.WriteString(d.text)
			err = errors.Join(err, f.Close())
		}
		return drafted{d, command, err}
	}
}

// edit gives the terminal to the editor.
func (a *app) edit(msg drafted) tea.Cmd {
	if msg.err != nil {
		a.busy, a.notice = false, msg.err.Error()
		return nil
	}
	cmd := exec.Command(msg.editor[0], append(msg.editor[1:], msg.draft.path)...)
	return tea.ExecProcess(cmd, func(err error) tea.Msg { return edited{msg.draft, err} })
}

// editor returns the command in $VISUAL or $EDITOR, or else the first common
// editor that is installed.
func editor() ([]string, error) {
	for _, name := range []string{"VISUAL", "EDITOR"} {
		if command := strings.Fields(os.Getenv(name)); len(command) > 0 {
			return command, nil
		}
	}
	for _, name := range []string{"nvim", "vim", "vi", "nano"} {
		if _, err := exec.LookPath(name); err == nil {
			return []string{name}, nil
		}
	}
	return nil, errors.New("no editor was found. Set $EDITOR")
}

// save sends what the editor left. An editor that ends with an error, such as
// :cq in Vim, says to forget it.
func (a *app) save(msg edited) tea.Cmd {
	d := msg.draft
	b, err := os.ReadFile(d.path)
	text := string(b)
	var left *exec.ExitError
	switch {
	case msg.err != nil && !errors.As(msg.err, &left):
		a.notice = fmt.Sprintf("the editor did not open: %v. Set $EDITOR to one that is installed", msg.err)
	case err != nil:
		a.notice = err.Error()
	case msg.err != nil, text == d.text:
	case strings.TrimSpace(text) == "":
		a.notice = "an issue without text was not saved. To delete it, press d"
	default:
		return a.request("was edited", func() (issue.Issue, error) {
			i, err := a.client.Edit(d.issue.Project, d.issue.Number, issue.Me, text)
			if err != nil {
				return i, fmt.Errorf("%w\nPress e to go on from what you wrote", err)
			}
			return i, os.Remove(d.path)
		})
	}
	if err := os.Remove(d.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		a.notice = err.Error()
	}
	return nil
}
