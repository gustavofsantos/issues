// Package tui is the terminal interface for people.
//
// It is one list. An issue opens in its place, and what a person writes is
// typed in the place where it stays. Besides looking at the list there are
// three things to be in the middle of: carrying an issue to another state,
// writing a new one and writing a note. Enter ends each of them, and esc leaves
// everything as it was.
package tui

import (
	"context"
	"errors"
	"slices"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/gustavofsantos/issues/internal/api"
	"github.com/gustavofsantos/issues/internal/client"
	"github.com/gustavofsantos/issues/internal/issue"
)

const (
	// maxUndo is how many changes can be undone, more than anyone remembers.
	maxUndo = 100
	// maxWaiting is how many keys wait for the daemon. Someone who leans on a
	// key while it does not answer does not want all of them later.
	maxWaiting = 1000
)

// Run shows the issues of a project, or of all of them if it is empty, until
// the person leaves.
func Run(c *client.Client, dir, project string) error {
	p := tea.NewProgram(newApp(c, dir, project))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.Watch(ctx, func() { p.Send(changed{}) })
	_, err := p.Run()
	return err
}

type mode int

const (
	looking mode = iota
	carrying
	adding
	noting
)

type app struct {
	client  *client.Client
	dir     string
	project string // empty for all of them

	issues  []issue.Issue // what is open, in the order of the daemon
	loaded  bool
	failure error       // why the list could not be read again
	open    *issue.Full // the one that shows its text and notes

	mode     mode
	selected string // id
	place    int    // of the selected issue, for when it leaves the list
	to       issue.State
	input    textinput.Model
	target   string // project of the new issue

	// One request at a time. The keys pressed meanwhile wait, so that each one
	// acts on what the keys before it left.
	busy    bool
	waiting []tea.Msg
	stale   bool // something changed meanwhile

	undo   []undoable
	notice string // what went wrong, until the next key

	width, height int
	theme         theme
	offset        int // first line of the list in sight
}

// undone is what a request says when it undid the last change.
const undone = "is as it was"

// undoable is a change that ctrl+z undoes.
type undoable struct {
	issue issue.Issue
	said  string // what it did
}

type (
	// changed says that something was written, here or by an agent.
	changed struct{}
	// answer is what a request brought, along with the list after it.
	answer struct {
		said    string
		changed issue.Issue // what the request was about, if it worked
		refused error

		issues  []issue.Issue
		open    *issue.Full
		failure error
	}
)

func newApp(c *client.Client, dir, project string) *app {
	input := textinput.New()
	input.Prompt = ""
	styles := input.Styles()
	styles.Cursor.Blink = false
	input.SetStyles(styles)
	return &app{client: c, dir: dir, project: project, input: input, theme: newTheme(nil, nil)}
}

func (a *app) Init() tea.Cmd {
	return tea.Batch(tea.RequestForegroundColor, tea.RequestBackgroundColor, a.request("", nil))
}

func (a *app) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	cmd := a.handle(msg)
	for !a.busy && len(a.waiting) > 0 {
		next := a.waiting[0]
		a.waiting = a.waiting[1:]
		cmd = tea.Batch(cmd, a.handle(next))
	}
	if a.stale && !a.busy {
		cmd = tea.Batch(cmd, a.request("", nil))
	}
	a.scroll()
	return a, cmd
}

func (a *app) handle(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.width, a.height = msg.Width, msg.Height
	case tea.ForegroundColorMsg:
		a.theme = newTheme(msg.Color, a.theme.bg)
	case tea.BackgroundColorMsg:
		a.theme = newTheme(a.theme.fg, msg.Color)
	case changed:
		a.stale = true // Update reads the list as soon as it can
	case answer:
		a.busy = false
		a.receive(msg)
	case drafted:
		return a.edit(msg)
	case edited:
		a.busy = false
		return a.save(msg)
	case tea.KeyPressMsg:
		switch {
		case msg.String() == "ctrl+c":
			return tea.Quit
		case a.busy:
			a.wait(msg)
		default:
			a.notice = ""
			return a.press(msg)
		}
	case tea.PasteMsg:
		switch {
		case a.busy:
			a.wait(msg)
		case a.mode == adding || a.mode == noting:
			return a.typed(msg)
		}
	}
	return nil
}

func (a *app) wait(msg tea.Msg) {
	if len(a.waiting) < maxWaiting {
		a.waiting = append(a.waiting, msg)
	}
}

// request runs act, if there is one, and then reads the list again. What act
// did is said, and can be undone.
func (a *app) request(said string, act func() (issue.Issue, error)) tea.Cmd {
	a.busy, a.stale = true, false
	open := a.open
	return func() tea.Msg {
		out := answer{said: said}
		if act != nil {
			out.changed, out.refused = act()
		}
		out.issues, out.failure = a.client.List(a.project, "")
		if open != nil && out.failure == nil {
			full, err := a.client.Get(open.Project, open.Number)
			var gone *api.Error
			switch {
			case err == nil:
				out.open = &full
			case !errors.As(err, &gone):
				out.failure = err
			}
		}
		return out
	}
}

func (a *app) receive(got answer) {
	var no *api.Error
	if got.said == undone && (got.refused == nil || errors.As(got.refused, &no)) {
		// Without an answer from the daemon, it can be tried again.
		a.undo = a.undo[:len(a.undo)-1]
	}
	if got.refused != nil {
		a.notice = got.refused.Error()
	} else if got.changed.Number > 0 {
		if got.changed.Revision > 0 {
			a.undo = append(a.undo, undoable{got.changed, a.name(got.changed) + " " + got.said})
			a.undo = a.undo[max(0, len(a.undo)-maxUndo):]
		}
		if a.mode != looking { // what was being written or carried is saved
			a.rest()
		}
		a.selected = got.changed.ID()
	}
	if a.failure = got.failure; got.failure != nil {
		return
	}
	a.show(got.issues, got.open)
}

// show brings the list up to date around what the person is in the middle of.
func (a *app) show(issues []issue.Issue, open *issue.Full) {
	before := a.current()
	a.issues, a.loaded = issues, true
	now := a.find(a.selected)
	switch {
	case a.mode == carrying && (now == nil || now.State != before.State || now.Owner != before.Owner):
		a.mode = looking
		a.notice = a.name(*before) + " changed meanwhile, so it was put back"
	case a.mode == noting && now == nil:
		// It is done. What is being written still goes to it.
		a.issues = append(slices.Clone(a.issues), *before)
		if open == nil {
			open = a.open
		}
	}
	if a.open != nil { // esc may have closed it since the request
		a.open = open
	}
	if a.open != nil && a.find(a.open.ID()) == nil {
		a.open = nil
	}
	a.settle()
}

// settle keeps the same issue selected, or the one that took its place.
func (a *app) settle() {
	rows := a.rows()
	at := slices.IndexFunc(rows, func(i issue.Issue) bool { return i.ID() == a.selected })
	if at < 0 {
		at = max(0, min(a.place, len(rows)-1))
	}
	a.place, a.selected = at, ""
	if at < len(rows) {
		a.selected = rows[at].ID()
	}
}

func (a *app) find(id string) *issue.Issue {
	if at := slices.IndexFunc(a.issues, func(i issue.Issue) bool { return i.ID() == id }); at >= 0 {
		return &a.issues[at]
	}
	return nil
}

func (a *app) current() *issue.Issue { return a.find(a.selected) }

// name is the shortest id that says which issue it is.
func (a *app) name(i issue.Issue) string {
	if a.project != "" {
		return strings.TrimPrefix(i.ID(), i.Project+"/")
	}
	return i.ID()
}

// rest goes back to only looking at the list.
func (a *app) rest() {
	a.mode = looking
	a.input.Reset()
	a.input.Blur()
	a.settle()
}

func (a *app) press(msg tea.KeyPressMsg) tea.Cmd {
	switch a.mode {
	case carrying:
		return a.carry(msg.String())
	case adding, noting:
		return a.write(msg)
	}
	k, i := msg.String(), a.current()
	switch k {
	case "esc":
		if a.open == nil {
			return tea.Quit
		}
		a.open = nil
		return nil
	case "ctrl+z":
		return a.undoLast()
	case "a":
		if a.target = a.project; a.target == "" && i != nil {
			a.target = i.Project
		}
		if a.target == "" || !a.loaded {
			return nil
		}
		a.mode = adding
		return a.input.Focus()
	}
	if i == nil {
		return nil
	}
	project, number := i.Project, i.Number
	switch k {
	case "up", "down":
		a.step(k)
	case "enter":
		return a.openUp(*i)
	case "n":
		a.mode = noting
		return tea.Batch(a.input.Focus(), a.openUp(*i))
	case "m":
		a.mode, a.to = carrying, firstStop(i.State)
	case "e":
		return a.draft(*i)
	case "d":
		return a.request("was deleted", func() (issue.Issue, error) { return a.client.Delete(project, number, issue.Me) })
	}
	return nil
}

// step selects another issue, after it went through all the lines of this one.
func (a *app) step(k string) {
	_, first, last := a.draw()
	height := a.room()
	rows := a.rows()
	switch {
	case k == "up" && a.offset > first:
		a.offset--
	case k == "down" && last > a.offset+height:
		a.offset++
	case k == "up":
		a.place = max(0, a.place-1)
	default:
		a.place = min(len(rows)-1, a.place+1)
	}
	a.selected = rows[a.place].ID()
}

func (a *app) openUp(i issue.Issue) tea.Cmd {
	if a.open != nil && a.open.ID() == i.ID() {
		return nil
	}
	a.open = &issue.Full{Issue: i}
	return a.request("", nil)
}

func (a *app) undoLast() tea.Cmd {
	if len(a.undo) == 0 {
		return nil
	}
	last := a.undo[len(a.undo)-1]
	return a.request(undone, func() (issue.Issue, error) {
		return a.client.Undo(last.issue.Project, last.issue.Number, last.issue.Revision, issue.Me)
	})
}

// firstStop is where an issue goes when it is picked up: what comes next in
// its life. Then m and enter are enough most of the times.
func firstStop(from issue.State) issue.State {
	if from == issue.Doing {
		return issue.Done
	}
	return issue.Doing
}

// stops are the states that an issue can be carried to, as they are on screen.
// Only a question brings one to waiting, so it only goes back there.
func stops(from issue.State) []issue.State {
	all := []issue.State{issue.Doing, issue.Todo, issue.Done}
	if from == issue.Waiting {
		return append([]issue.State{issue.Waiting}, all...)
	}
	return all
}

func (a *app) carry(k string) tea.Cmd {
	i := *a.current()
	to := stops(i.State)
	at := slices.Index(to, a.to)
	switch k {
	case "up":
		a.to = to[max(0, at-1)]
	case "down":
		a.to = to[min(len(to)-1, at+1)]
	case "esc":
		a.rest()
	case "enter":
		if a.to == i.State {
			a.rest()
			return nil
		}
		said := map[issue.State]string{issue.Todo: "is back in To do", issue.Doing: "is in Doing", issue.Done: "is done"}[a.to]
		to := a.to
		return a.request(said, func() (issue.Issue, error) { return a.client.Move(i.Project, i.Number, issue.Me, to) })
	}
	return nil
}

func (a *app) write(msg tea.KeyPressMsg) tea.Cmd {
	text := a.input.Value()
	switch msg.String() {
	case "esc":
		a.rest()
		return nil
	case "enter":
		if strings.TrimSpace(text) == "" {
			a.rest()
			return nil
		}
		if a.mode == adding {
			return a.request("was added", func() (issue.Issue, error) { return a.client.Add(a.target, issue.Me, text) })
		}
		i := *a.current()
		said := "has your note"
		if i.State == issue.Waiting {
			said = "has your answer"
		}
		return a.request(said, func() (issue.Issue, error) { return a.client.Note(i.Project, i.Number, issue.Me, text) })
	}
	return a.typed(msg)
}

func (a *app) typed(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	a.input, cmd = a.input.Update(msg)
	return cmd
}
