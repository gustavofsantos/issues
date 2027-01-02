package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/gustavofsantos/issues/internal/issue"
)

// An issue can be longer than the screen. The arrows go through all of it
// before they leave it, in both directions.
func TestArrowsReachAllTheText(t *testing.T) {
	var body []string
	for n := range 50 {
		body = append(body, fmt.Sprintf("line %d.", n+1))
	}
	long := issue.Issue{Project: "mem1", Number: 1, Title: "Long", State: issue.Todo}
	other := issue.Issue{Project: "mem1", Number: 2, Title: "Other", State: issue.Todo}
	a := newApp(nil, "", "mem1")
	a.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	a.open = &issue.Full{Issue: long, Body: strings.Join(body, "\n")}
	a.Update(answer{issues: []issue.Issue{long, other}, open: a.open})

	read := func(key rune, from, until string) {
		t.Helper()
		if a.selected != from {
			t.Fatalf("%s is selected, want %s", a.selected, from)
		}
		seen := map[string]bool{}
		for range 2 * len(body) {
			for line := range strings.Lines(a.View().Content) {
				for _, want := range body {
					seen[want] = seen[want] || strings.Contains(line, want)
				}
			}
			if a.selected == until && len(seen) > 0 && seen[body[0]] && seen[body[len(body)-1]] {
				break
			}
			a.Update(tea.KeyPressMsg{Code: key})
		}
		for _, line := range body {
			if !seen[line] {
				t.Errorf("%q was never on screen", line)
			}
		}
		if a.selected != until {
			t.Errorf("%s is selected, want %s", a.selected, until)
		}
	}
	read(tea.KeyDown, "mem1/1", "mem1/2")
	read(tea.KeyUp, "mem1/2", "mem1/1")
}
