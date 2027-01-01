package daemon

import (
	"os"
	"testing"
	"time"

	"github.com/gustavofsantos/issues/internal/api"
)

func TestStopsWhenIdle(t *testing.T) {
	dir, err := os.MkdirTemp("", "i5") // t.TempDir can pass the limit for a socket
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	done := make(chan error, 1)
	go func() { done <- Run(dir, 50*time.Millisecond) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still running")
	}
	if _, err := os.Stat(api.Socket(dir)); !os.IsNotExist(err) {
		t.Errorf("socket left behind: %v", err)
	}
}
