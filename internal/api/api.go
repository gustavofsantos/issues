// Package api is what the daemon and its clients agree on: where the data
// lives and the JSON they exchange over the unix socket.
package api

import (
	"fmt"
	"os"
	"path/filepath"
)

// Write is the body of every POST that changes an issue. Number is missing in
// /add, Text is only where something is written, and /undo takes only Change
// and Author.
type Write struct {
	Project string `json:"project"`
	Number  int    `json:"number,omitempty"`
	Author  string `json:"author"`
	Text    string `json:"text,omitempty"`
	To      string `json:"to,omitempty"`     // the state, in /move
	Change  int64  `json:"change,omitempty"` // the one to undo
}

// Error is the body of every response that is not 200.
type Error struct {
	Message string `json:"error"`
}

func (e *Error) Error() string { return e.Message }

// Health is the body of GET /health.
type Health struct {
	Build string `json:"build"`
}

// Dir returns the directory that holds everything i5 stores.
func Dir() (string, error) {
	if dir := os.Getenv("ISSUES_DIR"); dir != "" {
		return filepath.Abs(dir)
	}
	if dir := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "issues"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("where the issues are is unknown: %w. Set HOME, or ISSUES_DIR to their directory", err)
	}
	return filepath.Join(home, ".local", "share", "issues"), nil
}

// Socket returns the path of the daemon's socket in dir.
func Socket(dir string) string { return filepath.Join(dir, "issues.sock") }

// Database returns the path of the database in dir.
func Database(dir string) string { return filepath.Join(dir, "issues.db") }

// Log returns the path of the daemon's log in dir.
func Log(dir string) string { return filepath.Join(dir, "daemon.log") }

// Build identifies the running binary, so that a client can tell when the
// daemon was started from a different one.
func Build() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	info, err := os.Stat(exe)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%d-%d", info.Size(), info.ModTime().UnixNano())
}
