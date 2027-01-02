package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/gustavofsantos/issues/internal/issue"
)

const (
	// maxWidth keeps lines readable in wide terminals; the column is centered.
	maxWidth = 80
	margin   = 4
	// above is the lines over the list, and below the ones under it: what
	// happened and the keys.
	above, below        = 3, 2
	minWidth, minHeight = 20, above + below + 3
)

var sections = []struct {
	state issue.State
	title string
}{
	{issue.Waiting, "Waiting for you"},
	{issue.Doing, "Doing"},
	{issue.Todo, "To do"},
	{issue.Done, "Done"},
}

func section(state issue.State) int {
	for at, s := range sections {
		if s.state == state {
			return at
		}
	}
	return len(sections)
}

// rows are the issues from top to bottom. The one being carried is already
// where it goes.
func (a *app) rows() []issue.Issue {
	rows := slices.Clone(a.issues)
	if at := slices.IndexFunc(rows, func(i issue.Issue) bool { return i.ID() == a.selected }); a.mode == carrying && at >= 0 {
		rows[at].State = a.to
	}
	slices.SortStableFunc(rows, func(x, y issue.Issue) int {
		if x.State != y.State {
			return section(x.State) - section(y.State)
		}
		return x.CreatedAt.Compare(y.CreatedAt)
	})
	return rows
}

// draw returns the lines of the list, and which of them must be in sight.
func (a *app) draw() (lines []string, first, last int) {
	rows := a.rows()
	if len(rows) == 0 && a.mode != adding {
		return a.empty(), 0, 0
	}
	ids := 3
	for _, i := range rows {
		ids = max(ids, ansi.StringWidth(a.name(i)))
	}
	from := a.current()
	for at, s := range sections {
		var here []issue.Issue
		for _, i := range rows {
			if section(i.State) == at {
				here = append(here, i)
			}
		}
		writing := a.mode == adding && s.state == issue.Todo
		stop := a.mode == carrying && slices.Contains(stops(from.State), s.state)
		if len(here) == 0 && !writing && !stop {
			continue
		}
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		count := fmt.Sprint(len(here))
		if s.state == issue.Done { // only what is being carried is here
			count = ""
		}
		heading := len(lines)
		lines = append(lines, a.columns(a.theme.label.Render(s.title)+" "+a.theme.dim.Render(count), ""))
		for n, i := range here {
			selected := i.ID() == a.selected && a.mode != adding
			if selected {
				if first = len(lines); n == 0 {
					first = heading // it comes into sight with the first one
				}
			}
			lines = append(lines, a.row(i, ids, selected))
			if a.open != nil && a.open.ID() == i.ID() {
				lines = append(lines, a.block(selected)...)
			}
			if selected {
				last = len(lines)
			}
		}
		if writing {
			first, last = len(lines), len(lines)+1
			right := ""
			if a.project == "" {
				right = a.target + "/"
			}
			lines = append(lines, a.field("", right))
		}
	}
	if a.mode == noting { // what is being typed is at the end
		first = last - 1
	}
	return lines, first, last
}

func (a *app) row(i issue.Issue, ids int, selected bool) string {
	style := func(s lipgloss.Style) lipgloss.Style { return s }
	if selected {
		style = a.theme.selected
	}
	right := clean(i.Owner)
	if was := a.current(); a.mode == carrying && selected && was.State != a.to {
		right = "from " + sections[section(was.State)].title
	}
	id := a.name(i)
	right += strings.Repeat(" ", 2+max(0, ids-ansi.StringWidth(id))) + clean(id)
	inner := a.column() - 2*margin
	right = ansi.Truncate(right, inner, "…")
	title := ansi.Truncate(clean(i.Title), max(0, inner-ansi.StringWidth(right)-2), "…")
	gap := inner - ansi.StringWidth(title) - ansi.StringWidth(right)
	pad := func(n int) string { return style(a.theme.text).Render(strings.Repeat(" ", max(0, n))) }
	return pad(margin) + style(a.theme.text).Render(title) + pad(gap) + style(a.theme.dim).Render(right) + pad(margin)
}

// block is the text and the notes of the open issue.
func (a *app) block(selected bool) []string {
	th := a.theme
	bar := th.dim.Render("│") + " "
	var lines []string
	add := func(text string, font lipgloss.Style) {
		for _, line := range wrap(text, a.column()-2*margin-2) {
			lines = append(lines, a.columns(bar+font.Render(line), ""))
		}
	}
	blank := func() {
		if len(lines) > 0 {
			add("", th.text)
		}
	}
	if ansi.StringWidth(clean(a.open.Title)) > a.column()/2 { // the row may not have all of it
		add(a.open.Title, th.text)
	}
	if a.open.Body != "" {
		blank()
		add(a.open.Body, th.text)
	}
	for _, n := range a.open.Notes {
		blank()
		add(n.Author+", "+when(n.CreatedAt), th.dim)
		add(n.Text, th.text)
	}
	if a.mode == noting && selected {
		blank()
		return append(lines, a.field(bar+th.dim.Render(issue.Me)+"  ", ""))
	}
	if len(lines) == 0 {
		add("Nothing else was written.", th.dim)
	}
	return lines
}

// field is where the person types.
func (a *app) field(left, right string) string {
	room := a.column() - 2*margin - ansi.StringWidth(left) - ansi.StringWidth(right) - 1 // and the cursor
	if right != "" {
		room -= 2
	}
	a.input.SetWidth(max(1, room))
	// It can draw one cell more than its width.
	return a.columns(left+ansi.Truncate(a.input.View(), max(1, room)+1, ""), a.theme.dim.Render(right))
}

func (a *app) empty() []string {
	if !a.loaded {
		return nil
	}
	last := "Or press a to write the first one."
	if a.project == "" {
		last = "To write the first one, run i5 in a git repository."
	}
	var lines []string
	for _, text := range []string{
		"Nothing to do here.", "",
		"To teach your agents, add this line to the AGENTS.md of each project:", "",
		"Run `i5 guide` before you start a task, and follow it.", "", last,
	} {
		for _, line := range wrap(text, a.column()-2*margin) {
			lines = append(lines, a.columns(a.theme.text.Render(line), ""))
		}
	}
	return lines
}

func (a *app) column() int { return min(a.width, maxWidth) }

// room is how many lines of the list fit.
func (a *app) room() int { return max(1, a.height-above-below-max(0, len(a.problem())-1)) }

// scroll moves the list as little as possible to have the selected issue in
// sight, or as much of it as fits.
func (a *app) scroll() {
	lines, first, last := a.draw()
	height := a.room()
	low, high := min(first, last-height), max(first, last-height)
	if last-first <= height {
		low, high = last-height, first
	}
	a.offset = max(low, min(a.offset, high))
	a.offset = max(0, min(a.offset, len(lines)-height))
}

// problem is what went wrong, in lines, as far as there is room for it.
func (a *app) problem() []string {
	text := a.notice
	if text == "" && a.failure != nil {
		text = a.failure.Error()
	}
	if text == "" {
		return nil
	}
	lines := wrap(text, a.column()-2*margin)
	return lines[:min(len(lines), max(1, a.height-above-below-2))]
}

func (a *app) View() tea.View {
	v := tea.NewView("")
	v.AltScreen = true
	if a.width < minWidth || a.height < minHeight {
		v.SetContent(ansi.Truncate("too small", a.width, ""))
		return v
	}
	th := a.theme
	project, count := a.project, ""
	if project == "" {
		project = "all"
	}
	if a.loaded {
		count = fmt.Sprintf("%d open", len(a.issues))
	}
	screen := []string{
		a.columns(th.label.Render("Project:")+"     "+th.text.Render(clean(project)), ""),
		a.columns(th.label.Render("Issues:")+"      "+th.text.Render(count), ""),
		"",
	}
	lines, _, _ := a.draw()
	height := a.room()
	end := min(len(lines), a.offset+height)
	screen = append(screen, lines[min(a.offset, end):end]...)
	screen = append(screen, make([]string, above+height-len(screen))...)
	if problem := a.problem(); problem != nil {
		for _, line := range problem {
			screen = append(screen, a.columns(th.bad.Render(line), ""))
		}
	} else {
		more := ""
		switch {
		case a.offset > 0 && end < len(lines):
			more = "more above and below"
		case a.offset > 0:
			more = "more above"
		case end < len(lines):
			more = "more below"
		}
		screen = append(screen, a.columns(a.status(), th.dim.Render(more)))
	}
	screen = append(screen, a.footer())
	left := strings.Repeat(" ", (a.width-a.column())/2)
	v.SetContent(left + strings.Join(screen, "\n"+left))
	return v
}

// status says what ctrl+z undoes.
func (a *app) status() string {
	if a.mode != looking || len(a.undo) == 0 {
		return ""
	}
	return a.theme.text.Render(clean(a.undo[len(a.undo)-1].said)) + "   " + a.hints("ctrl+z undo")
}

// footer has all the keys that do something now. The last one leaves.
func (a *app) footer() string {
	i := a.current()
	var keys []string
	esc := "esc cancel"
	switch a.mode {
	case carrying:
		keys, esc = []string{"↑↓ carry", "enter leave it here"}, "esc put it back"
	case adding:
		keys = []string{"enter add"}
	case noting:
		keys = []string{"enter " + noun(i)}
	default:
		if i != nil && (a.open == nil || a.open.ID() != i.ID()) {
			keys = append(keys, "enter open")
		}
		if a.loaded && (a.project != "" || i != nil) {
			keys = append(keys, "a add")
		}
		if i != nil {
			keys = append(keys, "n "+noun(i), "m move", "e edit", "d delete")
		}
		if esc = "esc quit"; a.open != nil {
			esc = "esc close"
		}
	}
	room := a.column() - 2*margin - ansi.StringWidth(a.hints(esc)) - 2
	for len(keys) > 0 && ansi.StringWidth(a.hints(keys...)) > room {
		keys = keys[:len(keys)-1]
	}
	return a.columns(a.hints(keys...), a.hints(esc))
}

// noun is what a note to an issue is.
func noun(i *issue.Issue) string {
	if i.State == issue.Waiting {
		return "answer"
	}
	return "note"
}

// hints draws keys, each followed by what it does.
func (a *app) hints(keys ...string) string {
	var drawn []string
	for _, k := range keys {
		name, does, _ := strings.Cut(k, " ")
		drawn = append(drawn, a.theme.key.Render(name)+" "+a.theme.dim.Render(does))
	}
	return strings.Join(drawn, "   ")
}

// columns places text at the left margin, and at the right one.
func (a *app) columns(left, right string) string {
	inner := a.column() - 2*margin
	right = ansi.Truncate(right, inner, "…")
	taken := ansi.StringWidth(right) // a style can leave codes around no text
	if taken == 0 {
		return strings.Repeat(" ", margin) + ansi.Truncate(left, inner, "…")
	}
	left = ansi.Truncate(left, max(0, inner-taken-2), "…")
	return strings.Repeat(" ", margin) + left + strings.Repeat(" ", inner-taken-ansi.StringWidth(left)) + right
}

// wrap breaks plain text into lines. Styling them after that keeps each one
// inside its own escape sequences.
func wrap(text string, width int) []string {
	text = strings.Map(visible, strings.ReplaceAll(text, "\t", "    "))
	return strings.Split(ansi.Wrap(text, max(1, width), ""), "\n")
}

// clean makes text fit in one line.
func clean(text string) string {
	return strings.Map(visible, strings.NewReplacer("\t", " ", "\n", " ").Replace(text))
}

// visible leaves out what would reach past its place on the screen: controls,
// what changes the direction of text, and the zero-width space, which
// terminals do not agree on.
func visible(r rune) rune {
	if r != '\n' && unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u200b' {
		return -1
	}
	return r
}

func when(t time.Time) string {
	t = t.Local()
	if t.Year() != time.Now().Year() {
		return t.Format("2006-01-02 15:04")
	}
	return t.Format("Jan 2 15:04")
}
