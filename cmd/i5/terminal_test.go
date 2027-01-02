package main

import (
	"fmt"
	"image/color"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
	"github.com/creack/pty"
)

// patience is how long the screen can take to show something.
const patience = 10 * time.Second

// terminal runs the interface without a window.
type terminal struct {
	emulator *cvt.SafeEmulator
	pty      *os.File
	cmd      *exec.Cmd
}

func startTerminal(cmd *exec.Cmd) (*terminal, error) {
	const width, height = 80, 24
	cmd.Env = append(cmd.Env, "TERM=xterm-256color")
	file, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: width, Rows: height})
	if err != nil {
		return nil, err
	}
	t := &terminal{cvt.NewSafeEmulator(width, height), file, cmd}
	t.emulator.SetDefaultForegroundColor(color.White)
	t.emulator.SetDefaultBackgroundColor(color.Black)
	// Both end when close closes what they read.
	go io.Copy(file, t.emulator) // keys, and answers to what the program asks
	go io.Copy(t.emulator, file)
	return t, nil
}

var keys = map[string]cvt.KeyPressEvent{
	"enter": {Code: cvt.KeyEnter}, "esc": {Code: cvt.KeyEscape}, "up": {Code: cvt.KeyUp}, "down": {Code: cvt.KeyDown},
	"ctrl+z": {Code: 'z', Mod: cvt.ModCtrl},
}

func (t *terminal) press(names ...string) error {
	for _, name := range names {
		key, ok := keys[name]
		if !ok {
			if len(name) != 1 {
				return fmt.Errorf("unknown key %q", name)
			}
			key = cvt.KeyPressEvent{Code: rune(name[0]), Text: name}
		}
		t.emulator.SendKey(key)
	}
	return nil
}

// until waits for the screen to be as expected.
func (t *terminal) until(ok func(screen string) bool) error {
	for deadline := time.Now().Add(patience); ; time.Sleep(5 * time.Millisecond) {
		screen := ansi.Strip(t.emulator.Render()) // String reads without the lock
		if ok(screen) {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("after %s the screen is:\n%s", patience, screen)
		}
	}
}

func (t *terminal) close() {
	t.cmd.Process.Kill()
	t.pty.Close()
	t.emulator.Close()
	t.cmd.Wait()
}

var (
	spaces   = regexp.MustCompile(` +`)
	clock    = regexp.MustCompile(`[A-Z][a-z]{2} \d{1,2} \d\d:\d\d`)
	newlines = regexp.MustCompile(`\n{2,}`)
)

// squeeze leaves what a scenario is about: the words, in their lines.
func squeeze(screen string) string {
	var lines []string
	for line := range strings.Lines(clock.ReplaceAllString(screen, "<time>")) {
		lines = append(lines, strings.TrimSpace(spaces.ReplaceAllString(line, " ")))
	}
	return newlines.ReplaceAllString(strings.TrimSpace(strings.Join(lines, "\n")), "\n")
}
