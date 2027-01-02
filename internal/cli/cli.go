// Package cli is the command line that agents and scripts use.
package cli

import (
	"bufio"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"
	"github.com/gustavofsantos/issues/internal/api"
	"github.com/gustavofsantos/issues/internal/client"
	"github.com/gustavofsantos/issues/internal/daemon"
	"github.com/gustavofsantos/issues/internal/issue"
	"github.com/gustavofsantos/issues/internal/tui"
)

// guide is the whole manual. Agents read it at the start of every session.
//
//go:embed guide.txt
var guide string

// Session is where a command runs, and for whom.
type Session struct {
	Dir     string // where the issues are
	Project string // the one of the current directory; empty outside of any
	Author  string
	Stdin   io.Reader // nil if it is a keyboard
	Stdout  io.Writer
	Stderr  io.Writer
}

// Main runs one command for the current process and returns its exit code.
func Main(args []string) int {
	s := Session{Author: author(), Stdout: os.Stdout, Stderr: os.Stderr}
	if !isTerminal(os.Stdin) {
		s.Stdin = os.Stdin
	}
	var err error
	if s.Dir, err = api.Dir(); err != nil {
		return s.fail(err)
	}
	if slices.Equal(args, []string{"daemon"}) { // started by the client; nobody else needs it
		if err := daemon.Run(s.Dir, daemon.IdleTimeout); err != nil {
			return s.fail(err)
		}
		return 0
	}
	if s.Project, err = currentProject("."); err != nil {
		return s.fail(err)
	}
	if len(args) == 0 && s.Author == issue.Me && s.Stdin == nil && isTerminal(os.Stdout) {
		return s.interact()
	}
	return s.Run(args)
}

// interact shows the interface.
func (s Session) interact() int {
	c, err := client.Connect(s.Dir)
	if err == nil {
		defer c.Close()
		err = tui.Run(c, s.Dir, s.Project)
	}
	if err != nil {
		return s.fail(err)
	}
	return 0
}

func (s Session) fail(err error) int {
	fmt.Fprintln(s.Stderr, "error:", err)
	return 1
}

// Run executes one command and returns the exit code.
func (s Session) Run(args []string) int {
	out := bufio.NewWriter(s.Stdout)
	err := s.run(out, args)
	if failure := out.Flush(); failure != nil && err == nil {
		err = fmt.Errorf("the command worked, but printing its output failed: %w", failure)
	}
	if err != nil {
		return s.fail(err)
	}
	return 0
}

// commands run with a connection to the daemon and what follows their name.
var commands = map[string]func(Session, *client.Client, io.Writer, []string) error{
	"list": Session.list,
	"show": Session.show,
	"add":  Session.add,
	"take": func(s Session, c *client.Client, out io.Writer, args []string) error {
		return s.move(out, "take", args, "is yours", c.Take)
	},
	"done": func(s Session, c *client.Client, out io.Writer, args []string) error {
		return s.move(out, "done", args, "is done", c.Finish)
	},
	"note": func(s Session, c *client.Client, out io.Writer, args []string) error {
		return s.write(out, "note", args, c.Note)
	},
	"ask": func(s Session, c *client.Client, out io.Writer, args []string) error {
		return s.write(out, "ask", args, c.Ask)
	},
}

func (s Session) run(out io.Writer, args []string) error {
	if len(args) == 0 {
		args = []string{"guide"}
	}
	verb, args := args[0], args[1:]
	if verb == "--version" {
		_, err := fmt.Fprintln(out, "i5", version())
		return err
	}
	help := slices.Contains([]string{"guide", "help", "-h", "--help"}, verb) ||
		slices.Contains(args, "-h") || slices.Contains(args, "--help")
	command, ok := commands[verb]
	if !ok && !help {
		return fmt.Errorf("unknown command %.40q. See them all: i5 guide", verb)
	}
	c, err := client.Connect(s.Dir)
	if err != nil {
		return err
	}
	defer c.Close()
	if help {
		return s.guide(c, out)
	}
	return command(s, c, out, args)
}

// version is the tag of the release, or what Go makes of the commit when there
// is none.
func version() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return strings.TrimPrefix(info.Main.Version, "v")
	}
	return "unknown"
}

// guide prints the manual, which ends with how the project is now.
func (s Session) guide(c *client.Client, out io.Writer) error {
	open, err := c.List(s.Project, "")
	if err != nil {
		return err
	}
	var waiting, doing []string
	todo := 0
	for _, i := range open {
		switch i.State {
		case issue.Waiting:
			waiting = append(waiting, s.name(i))
		case issue.Doing:
			doing = append(doing, fmt.Sprintf("%s (%s)", s.name(i), i.Owner))
		default:
			todo++
		}
	}
	var now []string
	if len(waiting) > 0 {
		now = append(now, "Waiting for an answer: "+strings.Join(waiting, ", ")+".")
	}
	if len(doing) > 0 {
		now = append(now, "Doing: "+strings.Join(doing, ", ")+".")
	}
	now = append(now, fmt.Sprintf("To do: %d.", todo))
	_, err = fmt.Fprintf(out, "%s\n%s\n", guide, strings.Join(now, " "))
	return err
}

func (s Session) list(c *client.Client, out io.Writer, args []string) error {
	states := []string{string(issue.Todo), string(issue.Doing), string(issue.Waiting), string(issue.Done)}
	if len(args) > 1 || len(args) == 1 && !slices.Contains(states, args[0]) {
		return errors.New("list takes one state, which is todo, doing, waiting or done. To search: i5 list | grep word")
	}
	found, err := c.List(s.Project, issue.State(strings.Join(args, "")))
	if err != nil {
		return err
	}
	for _, i := range found {
		owner := i.Owner
		if owner == "" {
			owner = "-"
		}
		if _, err := fmt.Fprintf(out, "%s\t%s\t%s\t%s\n", s.name(i), i.State, owner, i.Title); err != nil {
			return err
		}
	}
	return nil
}

// show prints one field per line, then the text, then the notes. The last line
// is the last one of the latest note.
func (s Session) show(c *client.Client, out io.Writer, args []string) error {
	project, number, err := s.oneID("show", args)
	if err != nil {
		return err
	}
	i, err := c.Get(project, number)
	if err != nil {
		return s.shorten(err, project, number)
	}
	// The long id also works where the output of a pipe ends up.
	fmt.Fprintf(out, "issue: %s\nstate: %s\n", i.ID(), i.State)
	if i.Owner != "" {
		fmt.Fprintf(out, "owner: %s\n", i.Owner)
	}
	fmt.Fprintf(out, "filed: %s, %s\n\n%s\n", i.Author, minute(i.CreatedAt), i.Title)
	if i.Body != "" {
		fmt.Fprintf(out, "\n%s\n", i.Body)
	}
	for _, n := range i.Notes {
		verb := "wrote"
		if n.Question {
			verb = "asked"
		}
		fmt.Fprintf(out, "\n%s %s, %s:\n%s\n", n.Author, verb, minute(n.CreatedAt), n.Text)
	}
	return nil
}

func (s Session) add(c *client.Client, out io.Writer, args []string) error {
	if len(args) > 0 {
		return stdinUsage("add", "the text is not an argument")
	}
	if s.Project == "" {
		return errors.New("an issue belongs to a project, and this directory is not in a git repository. Run i5 add inside of one. Nothing was saved")
	}
	text, err := s.read("add")
	if err != nil {
		return err
	}
	i, err := c.Add(s.Project, s.Author, text)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, i.Number)
	return err
}

// move is a command that takes only an id.
func (s Session) move(out io.Writer, verb string, args []string, result string, call func(string, int, string) (issue.Issue, error)) error {
	project, number, err := s.oneID(verb, args)
	if err != nil {
		return err
	}
	i, err := call(project, number, s.Author)
	if err != nil {
		return s.shorten(err, project, number)
	}
	_, err = fmt.Fprintln(out, s.name(i), result)
	return err
}

// write is a command that takes an id and a text.
func (s Session) write(out io.Writer, verb string, args []string, call func(string, int, string, string) (issue.Issue, error)) error {
	if len(args) > 1 {
		return stdinUsage(verb+" 12", verb+" takes one issue, and the text is not an argument")
	}
	project, number, err := s.oneID(verb, args)
	if err != nil {
		return err
	}
	text, err := s.read(verb + " " + args[0])
	if err != nil {
		return err
	}
	i, err := call(project, number, s.Author, text)
	if err != nil {
		return s.shorten(err, project, number)
	}
	result := "has your note"
	if i.State == issue.Waiting {
		result = "is waiting for an answer"
	}
	_, err = fmt.Fprintln(out, s.name(i), result)
	return err
}

// name is the shortest id that works in the current directory.
func (s Session) name(i issue.Issue) string {
	if i.Project == s.Project {
		return strconv.Itoa(i.Number)
	}
	return i.ID()
}

// shorten makes an error call an issue what this session calls it.
func (s Session) shorten(err error, project string, number int) error {
	var failure *api.Error
	if errors.As(err, &failure) && project == s.Project {
		return errors.New(strings.ReplaceAll(failure.Message, issue.ID(project, number), strconv.Itoa(number)))
	}
	return err
}

func (s Session) oneID(verb string, args []string) (project string, number int, err error) {
	if len(args) != 1 {
		return "", 0, fmt.Errorf("%s takes one issue: i5 %[1]s 12. See what is open: i5 list", verb)
	}
	return parseID(args[0], s.Project)
}

func (s Session) read(command string) (string, error) {
	if s.Stdin == nil {
		return "", stdinUsage(command, "the text comes from a pipe, not from the keyboard")
	}
	// One more byte than the limit is enough to refuse it.
	text, err := io.ReadAll(io.LimitReader(s.Stdin, issue.MaxText+1))
	if err != nil {
		return "", fmt.Errorf("reading the text from stdin: %w. Nothing was saved", err)
	}
	return string(text), nil
}

// stdinUsage explains the only way to pass text. As an argument, the shell
// would run anything between backticks before i5 could see it.
func stdinUsage(command, problem string) error {
	return fmt.Errorf("%s. Nothing was saved. Write it like this:\n\ni5 %s <<'EOF'\nThe text\nEOF", problem, command)
}

func minute(t time.Time) string { return t.Local().Format("2006-01-02 15:04") }

// author names who is writing. It is a hint, not proof.
func author() string {
	if name := harness(); name != "" {
		return name
	}
	if isTerminal(os.Stdout) || isTerminal(os.Stderr) {
		return issue.Me
	}
	return "agent"
}

// harness returns the agent that is running this command, if it says so.
func harness() string {
	// For example claude-code_2-1-358_agent.
	name, _, _ := strings.Cut(strings.ToLower(os.Getenv("AI_AGENT")), "_")
	if issue.CheckAuthor(name) == nil && name != issue.Me {
		return name
	}
	// CURSOR_TRACE_ID is not here: Cursor also sets it in the person's terminal.
	for _, h := range [][2]string{
		{"CLAUDECODE", "claude-code"},
		{"CURSOR_AGENT", "cursor"},
		{"CODEX_SANDBOX", "codex"},
		{"GEMINI_CLI", "gemini"},
	} {
		if os.Getenv(h[0]) != "" {
			return h[1]
		}
	}
	return ""
}

func isTerminal(f *os.File) bool { return term.IsTerminal(f.Fd()) }
