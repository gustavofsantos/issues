package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/cucumber/godog"
	"github.com/gustavofsantos/issues/internal/api"
	"github.com/gustavofsantos/issues/internal/cli"
)

// The test binary stands in for i5, so the features use the real processes:
// the command, the daemon that it starts and the socket between them.
func TestMain(m *testing.M) {
	// The workers of a fuzz test have the variable too, and are not i5.
	worker := len(os.Args) > 1 && strings.HasPrefix(os.Args[1], "-test.")
	switch main := os.Getenv("I5_TEST_MAIN"); {
	case worker && main != "":
		// Go interrupts a slow worker at the end, which stops the daemon in it. The
		// next command would start one that outlives the worker, and Go would wait
		// for it.
		os.Setenv("I5_TEST_MAIN", "never")
	case main == "never":
		os.Exit(1)
	case main != "":
		os.Exit(cli.Main(os.Args[1:]))
	default:
		os.Setenv("I5_TEST_MAIN", "1")
	}
	os.Exit(m.Run())
}

func TestFeatures(t *testing.T) {
	suite := godog.TestSuite{
		ScenarioInitializer: steps,
		Options:             &godog.Options{Format: "pretty", Paths: []string{"../../features"}, TestingT: t, Strict: true},
	}
	if suite.Run() != 0 {
		t.Error("some scenario failed")
	}
}

// world is the computer of one scenario.
type world struct {
	root      string // holds the repositories and the data
	here      string // the current directory
	output    string // of the last command
	err       error
	succeeded int // of the sessions that ran at the same time
	terminal  *terminal
}

func steps(sc *godog.ScenarioContext) {
	w := &world{}
	sc.Before(func(ctx context.Context, _ *godog.Scenario) (context.Context, error) {
		// Not under the path of the test, which can pass the limit for a socket.
		root, err := os.MkdirTemp("", "i5")
		*w = world{root: root, here: root}
		return ctx, err
	})
	sc.After(func(ctx context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
		if w.terminal != nil {
			w.terminal.close()
		}
		return ctx, errors.Join(w.killDaemon(), os.RemoveAll(w.root))
	})
	sc.Step(`^I am in the project "([^"]*)"$`, w.enterProject)
	sc.Step(`^I am in a worktree of "([^"]*)"$`, w.enterWorktree)
	sc.Step(`^I am outside of any project$`, func() { w.here = w.root })
	sc.Step(`^the issues? "([^"]*)"(?: and "([^"]*)")?$`, w.file)
	sc.Step(`^(I|[a-z-]+) runs? "([^"]*)"$`, func(who, command string) { w.output, w.err = w.run(who, command, "") })
	sc.Step(`^(I|[a-z-]+) runs? "([^"]*)" with:$`, func(who, command string, text *godog.DocString) {
		w.output, w.err = w.run(who, command, strings.ReplaceAll(text.Content, "<esc>", "\x1b"))
	})
	sc.Step(`^(\d+) sessions of ([a-z-]+) run "([^"]*)" at the same time$`, w.runTogether)
	sc.Step(`^I open i5$`, w.open)
	sc.Step(`^I press "([^"]*)"$`, func(keys string) error { return w.terminal.press(strings.Fields(keys)...) })
	sc.Step(`^I type "([^"]*)"$`, func(text string) { w.terminal.emulator.SendText(text) })
	sc.Step(`^my editor will write:$`, func(text *godog.DocString) error {
		return os.WriteFile(filepath.Join(w.root, "text"), []byte(text.Content+"\n"), 0o600)
	})
	sc.Step(`^the screen shows "([^"]*)"$`, func(want string) error {
		return w.terminal.until(func(screen string) bool { return strings.Contains(screen, want) })
	})
	sc.Step(`^the screen no longer shows "([^"]*)"$`, func(gone string) error {
		return w.terminal.until(func(screen string) bool { return !strings.Contains(screen, gone) })
	})
	sc.Step(`^the screen shows:$`, func(want *godog.DocString) error {
		return w.terminal.until(func(screen string) bool { return strings.Contains(squeeze(screen), squeeze(want.Content)) })
	})
	sc.Step(`^the daemon is killed$`, w.killDaemon)
	sc.Step(`^the database is damaged$`, w.damage)
	sc.Step(`^it prints "([^"]*)"$`, w.prints)
	sc.Step(`^it prints:$`, func(want *godog.DocString) error { return w.prints(want.Content) })
	sc.Step(`^the last line is "([^"]*)"$`, func(want string) error {
		return same(w.output[strings.LastIndexByte(w.output, '\n')+1:], want)
	})
	sc.Step(`^it fails with "([^"]*)"$`, w.fails)
	sc.Step(`^(\d+) of them succeeds?$`, func(want int) error {
		return same(fmt.Sprint(w.succeeded), fmt.Sprint(want))
	})
}

func (w *world) data() string { return filepath.Join(w.root, "data") }

func git(args ...string) error {
	if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
		return fmt.Errorf("git %v: %w\n%s", args, err, out)
	}
	return nil
}

func (w *world) enterProject(name string) error {
	w.here = filepath.Join(w.root, name)
	return git("init", "--quiet", w.here)
}

func (w *world) enterWorktree(project string) error {
	repository := filepath.Join(w.root, project)
	w.here = filepath.Join(w.root, "elsewhere")
	return errors.Join(
		git("-C", repository, "-c", "user.name=i5", "-c", "user.email=i5@localhost", "commit", "--quiet", "--allow-empty", "--message=first"),
		git("-C", repository, "worktree", "add", "--quiet", w.here))
}

func (w *world) file(first, second string) error {
	for _, title := range []string{first, second} {
		if title == "" {
			continue
		}
		if out, err := w.run("I", "i5 add", title); err != nil {
			return fmt.Errorf("%w: %s", err, out)
		}
	}
	return nil
}

// open starts the interface. Its editor writes what the scenario said.
func (w *world) open() error {
	editor := filepath.Join(w.root, "editor")
	if err := os.WriteFile(editor, []byte("#!/bin/sh\ncat '"+w.root+"/text' > \"$1\"\n"), 0o700); err != nil {
		return err
	}
	cmd := exec.Command(os.Args[0])
	cmd.Dir = w.here
	cmd.Env = []string{"I5_TEST_MAIN=1", "ISSUES_DIR=" + w.data(), "PATH=" + os.Getenv("PATH"), "HOME=" + w.root, "EDITOR=" + editor}
	var err error
	if w.terminal, err = startTerminal(cmd); err != nil {
		return err
	}
	return w.terminal.until(func(screen string) bool { return strings.Contains(squeeze(screen), " open\n") })
}

// run returns what a command prints, errors included.
func (w *world) run(who, command, stdin string) (string, error) {
	cmd := exec.Command(os.Args[0], strings.Fields(command)[1:]...)
	cmd.Dir = w.here
	cmd.Env = []string{"I5_TEST_MAIN=1", "ISSUES_DIR=" + w.data(), "PATH=" + os.Getenv("PATH"), "HOME=" + w.root}
	cmd.Stdin = strings.NewReader(stdin)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if who != "I" {
		cmd.Env = append(cmd.Env, "AI_AGENT="+who)
		err := cmd.Run()
		return strings.TrimSpace(out.String()), err
	}
	// i5 knows a person by the terminal.
	screen, terminal, err := pty.Open()
	if err != nil {
		return "", err
	}
	defer screen.Close()
	cmd.Stderr = terminal
	err = cmd.Run()
	terminal.Close()
	if err != nil {
		// Reading ends in an error when the other side is closed.
		_, _ = io.Copy(&out, screen)
	}
	return strings.TrimSpace(out.String()), err
}

func (w *world) runTogether(sessions int, who, command string) {
	var all sync.WaitGroup
	var mu sync.Mutex
	for range sessions {
		all.Go(func() {
			_, err := w.run(who, command, "")
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				w.succeeded++
			}
		})
	}
	all.Wait()
}

var started = regexp.MustCompile(`started pid=(\d+)`)

// killDaemon gives the daemon no time to close anything. Its socket stays.
func (w *world) killDaemon() error {
	log, err := os.ReadFile(api.Log(w.data()))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	all := started.FindAllSubmatch(log, -1)
	if err != nil || len(all) == 0 {
		return err
	}
	pid := string(all[len(all)-1][1])
	if err := exec.Command("kill", "-9", pid).Run(); err != nil {
		return fmt.Errorf("killing the daemon: %w", err)
	}
	// The process can stay listed for a while, but it no longer answers.
	for range 500 {
		conn, err := net.Dial("unix", api.Socket(w.data()))
		if err != nil {
			return nil
		}
		conn.Close()
		time.Sleep(10 * time.Millisecond)
	}
	return errors.New("the daemon is still there")
}

func (w *world) damage() error {
	return errors.Join(os.Mkdir(w.data(), 0o700),
		os.WriteFile(api.Database(w.data()), bytes.Repeat([]byte("not a database"), 100), 0o600))
}

func (w *world) prints(want string) error {
	if w.err != nil {
		return fmt.Errorf("%w: %s", w.err, w.output)
	}
	return same(w.output, want)
}

func (w *world) fails(want string) error {
	if w.err == nil {
		return fmt.Errorf("it worked, and printed: %s", w.output)
	}
	if !strings.Contains(timeRE.ReplaceAllString(w.output, "<time>"), want) {
		return fmt.Errorf("it printed: %s", w.output)
	}
	return nil
}

var timeRE = regexp.MustCompile(`\d{4}-\d\d-\d\d \d\d:\d\d`)

func same(got, want string) error {
	got = timeRE.ReplaceAllString(got, "<time>")
	if want = strings.ReplaceAll(want, "<tab>", "\t"); got != want {
		return fmt.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	return nil
}
