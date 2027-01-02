package main

import (
	"bytes"
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/gustavofsantos/issues/internal/api"
	"github.com/gustavofsantos/issues/internal/cli"
	"github.com/gustavofsantos/issues/internal/client"
	"github.com/gustavofsantos/issues/internal/daemon"
	"github.com/gustavofsantos/issues/internal/issue"
)

const maxSteps = 24

// FuzzSessions lets several agents and a person use i5 at random, with any
// text, while the daemon restarts. It does not know what each command should
// do, which is for the features to say. It checks what must be true after any
// of them. Two bytes of script are one step.
func FuzzSessions(f *testing.F) {
	f.Add([]byte("a0t0k0n1d0t1r0k5n4l0g0"), "Fix it\nsoon")
	f.Add([]byte{0, 0, 0, 1, 2, 4, 4, 5, 3, 4, 7, 0, 5, 5, 2, 4}, "\x1b[31mred\x1b[0m\r\n\xff\u200b\tnext\r")
	f.Add([]byte{0, 3, 2, 3, 4, 3, 3, 0, 5, 0, 1, 0, 0, 9, 3, 2}, strings.Repeat("long ", 60)+"\n\n--- \x00")
	f.Add([]byte{0, 0, 2, 1, 4, 1, 8, 0, 8, 4, 8, 8, 8, 12, 8, 16, 8, 20}, "Fix it\nsoon")
	f.Fuzz(func(t *testing.T, script []byte, text string) {
		p := start(t)
		for n := 0; n+1 < len(script) && n < 2*maxSteps; n += 2 {
			p.step(script[n], script[n+1], text)
		}
		p.stop()
		if words := strings.TrimSpace(text); len(words) > 8 && strings.Contains(p.log.String(), words) {
			t.Errorf("the log has the text of an issue:\n%s", p.log.String())
		}
	})
}

// product is i5 in one process: the command line, the daemon and the socket.
type product struct {
	t       *testing.T
	dir     string
	log     bytes.Buffer // read it only after stop
	stopped chan error
	steps   []string
	seen    map[string]string // what show prints for each issue
}

func start(t *testing.T) *product {
	dir, err := os.MkdirTemp("", "i5")
	if err != nil {
		t.Fatal(err)
	}
	p := &product{t: t, dir: dir, seen: map[string]string{}}
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&p.log, nil)))
	p.serve()
	t.Cleanup(func() {
		p.stop()
		slog.SetDefault(before)
		os.RemoveAll(dir)
	})
	return p
}

func (p *product) serve() {
	p.stopped = make(chan error, 1)
	go func() { p.stopped <- daemon.Run(p.dir, time.Hour) }()
	for range 5000 { // or the command would start a daemon of its own
		if _, err := os.Stat(api.Socket(p.dir)); err == nil {
			return
		}
		time.Sleep(time.Millisecond)
	}
	p.t.Fatal("the daemon did not start")
}

func (p *product) stop() {
	if p.stopped == nil {
		return
	}
	c, err := client.Connect(p.dir)
	if err == nil {
		err = c.Shutdown()
	}
	if err == nil {
		err = <-p.stopped
	}
	p.stopped = nil
	if err != nil {
		p.fail("stopping: %v", err)
	}
}

func (p *product) fail(format string, args ...any) {
	p.t.Helper()
	p.t.Fatalf("%s\nsteps:\n%s", fmt.Sprintf(format, args...), strings.Join(p.steps, "\n"))
}

func (p *product) run(who, stdin string, args ...string) (stdout, stderr string, ok bool) {
	var out, problem bytes.Buffer
	s := cli.Session{Dir: p.dir, Project: "mem1", Author: who, Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &problem}
	ok = s.Run(args) == 0
	return out.String(), problem.String(), ok
}

var verbs = []string{"add", "add", "take", "note", "ask", "done", "list", "restart", "undo"}

func (p *product) step(what, how byte, text string) {
	verb := verbs[int(what)%len(verbs)]
	who := []string{issue.Me, "codex", "claude-code", "cursor"}[how%4]
	id := fmt.Sprint(int(how/4)%(len(p.seen)+2) + 1) // sometimes one that does not exist
	text = text[int(how)%(len(text)+1):]             // it may cut a character in half
	p.steps = append(p.steps, fmt.Sprintf("%s: i5 %s %s, %.60q", who, verb, id, text))
	if verb == "restart" {
		p.stop()
		p.serve()
		p.check("", false)
		return
	}
	if verb == "undo" {
		p.undo(int(how), id, text)
		p.check("", false) // as if nothing had happened
		return
	}
	args := []string{verb, id}
	if verb == "add" || verb == "list" {
		args = args[:1]
	}
	out, problem, ok := p.run(who, text, args...)
	if verb == "add" && ok {
		id = strings.TrimSpace(out)
	}
	if !ok && !strings.HasPrefix(problem, "error: ") || ok && problem != "" {
		p.fail("worked: %v, and said %q", ok, problem)
	}
	for _, defect := range []string{"defect", "failed", "stopped answering", "bad request"} {
		if strings.Contains(problem, defect) {
			p.fail("%s", problem)
		}
	}
	p.check(id, ok && verb != "list")
	if wrote := verb == "add" || verb == "note" || verb == "ask"; ok && wrote {
		for word := range strings.FieldsSeq(issue.Clean(text)) {
			if !strings.Contains(p.seen[id], word) {
				p.fail("%q was lost from %s:\n%s", word, id, p.seen[id])
			}
		}
	}
}

// undo changes an issue as only the interface does, and undoes it.
func (p *product) undo(how int, id, text string) {
	c, err := client.Connect(p.dir)
	if err != nil {
		p.fail("%v", err)
	}
	defer c.Close()
	number, err := strconv.Atoi(id)
	if err != nil {
		p.fail("%v", err)
	}
	var i issue.Issue
	switch how / 4 % 5 { // the rest of how says which issue and text
	case 0:
		i, err = c.Move("mem1", number, issue.Me, issue.Todo)
	case 1:
		i, err = c.Move("mem1", number, issue.Me, issue.Done)
	case 2:
		i, err = c.Edit("mem1", number, issue.Me, text)
	case 3:
		i, err = c.Note("mem1", number, issue.Me, text)
	case 4:
		i, err = c.Delete("mem1", number, issue.Me)
	}
	if err != nil || i.Revision == 0 { // it is missing, or it was like that already
		return
	}
	if _, err := c.Undo("mem1", number, i.Revision, issue.Me); err != nil {
		p.fail("undo: %v", err)
	}
}

var row = regexp.MustCompile(`^(\d+)\t(todo\t-|(?:doing|waiting|done)\t[a-z-]+)\t([^\t]+)$`)

// check reads everything again. Only the issue changed may be different, and
// what was written in it stays.
func (p *product) check(changed string, allowed bool) {
	open, _, _ := p.run("codex", "", "list")
	done, _, _ := p.run("codex", "", "list", "done")
	now := map[string]string{}
	for line := range strings.Lines(open + done) {
		columns := row.FindStringSubmatch(strings.TrimSuffix(line, "\n"))
		if columns == nil {
			p.fail("not a row of a list: %q", line)
		}
		if _, twice := now[columns[1]]; twice {
			p.fail("%s is there twice:\n%s", columns[1], open+done)
		}
		shown, problem, ok := p.run("codex", "", "show", columns[1])
		if !ok {
			p.fail("show %s: %s", columns[1], problem)
		}
		if strings.ContainsFunc(shown, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }) {
			p.fail("a control character would reach the terminal: %q", shown)
		}
		now[columns[1]] = shown
	}
	for id, before := range p.seen {
		after, there := now[id]
		switch {
		case !there:
			p.fail("%s is gone", id)
		case after != before && (id != changed || !allowed):
			p.fail("%s changed from:\n%s\nto:\n%s", id, before, after)
		case !strings.HasPrefix(written(after), written(before)):
			p.fail("something written in %s was lost. Before:\n%s\nafter:\n%s", id, before, after)
		}
	}
	for n := range len(now) {
		if _, there := now[fmt.Sprint(n+1)]; !there {
			p.fail("the numbers have a gap at %d", n+1)
		}
	}
	if grew := len(now) - len(p.seen); grew < 0 || grew > 1 {
		p.fail("one step added %d issues", grew)
	}
	p.seen = now
}

// written is what show prints, without the state and the owner.
func written(shown string) string {
	lines := strings.Split(shown, "\n")
	return strings.Join(lines[slices.IndexFunc(lines, func(line string) bool { return strings.HasPrefix(line, "filed: ") }):], "\n")
}
