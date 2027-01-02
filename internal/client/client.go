// Package client talks to the daemon, starting it when needed.
package client

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/gustavofsantos/issues/internal/api"
	"github.com/gustavofsantos/issues/internal/issue"
)

const (
	startTimeout = 10 * time.Second
	// callTimeout is far above what any request takes; it only ends the wait
	// for a daemon that is stuck.
	callTimeout = 30 * time.Second
	// maxRestarts is how many times to start again a daemon that ends without
	// saying why, as one does when it is killed.
	maxRestarts = 5
	pause       = 20 * time.Millisecond
)

// Client is a connection to the daemon that serves one directory.
type Client struct {
	dir  string
	http *http.Client
}

// Connect returns a client for dir. It starts the daemon if none is running,
// and replaces one that was started from another build of i5.
func Connect(dir string) (*Client, error) {
	dial := func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", api.Socket(dir))
	}
	c := &Client{dir: dir, http: &http.Client{Transport: &http.Transport{DialContext: dial}}}
	return c, c.ensure(api.Build())
}

// Close ends the connection. The daemon goes on.
func (c *Client) Close() { c.http.CloseIdleConnections() }

// ensure waits until a daemon answers. An empty build accepts any daemon.
func (c *Client) ensure(build string) error {
	deadline := time.Now().Add(startTimeout)
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	var exited chan error // not nil once a daemon was started
	logged := c.logSize()
	restarts := 0
	for {
		var health api.Health
		err := c.send(ctx, "GET", "/health", nil, &health)
		switch {
		case err == nil && (build == "" || health.Build == build):
			return nil
		case err == nil:
			// It may already be stopping, so the answer does not matter.
			_ = c.shutdown(ctx)
		case ctx.Err() != nil: // it took the connection but did not answer
		case exited == nil:
			if exited, err = c.start(); err != nil {
				return err
			}
		}
		select {
		case err := <-exited:
			if err == nil {
				exited = nil // another daemon was serving; look again
				continue
			}
			if reason := c.logSince(logged); reason != "" {
				return fmt.Errorf("the daemon did not start: %s", reason)
			}
			if restarts < maxRestarts {
				restarts++
				exited = nil
				continue
			}
			return fmt.Errorf("the daemon did not start: %w, and nothing in %s says why", err, api.Log(c.dir))
		case <-time.After(pause):
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the daemon of %s did not answer in %v. Stop the process \"i5 daemon\" and try again", c.dir, startTimeout)
		}
	}
}

// start runs the daemon detached from this process and its terminal.
func (c *Client) start() (chan error, error) {
	unwritable := func(err error) error {
		return fmt.Errorf("i5 keeps the issues in %s and must be able to write there: %w", c.dir, err)
	}
	if err := os.MkdirAll(c.dir, 0o700); err != nil {
		return nil, unwritable(err)
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	log, err := os.OpenFile(api.Log(c.dir), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, unwritable(err)
	}
	defer log.Close()
	cmd := exec.Command(exe, "daemon")
	cmd.Dir = c.dir
	cmd.Env = append(os.Environ(), "ISSUES_DIR="+c.dir)
	cmd.Stdout, cmd.Stderr = log, log
	// In its own session, closing the terminal or stopping the command of an
	// agent does not stop it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("the daemon did not start: %w", err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	return exited, nil
}

func (c *Client) logSize() int64 {
	info, err := os.Stat(api.Log(c.dir))
	if err != nil {
		return 0
	}
	return info.Size()
}

// logSince returns the last error in the log after the first size bytes, which
// are about earlier daemons. A crash has no such line: then it is the first one
// that is not about a normal start or stop.
func (c *Client) logSince(size int64) string {
	log, err := os.ReadFile(api.Log(c.dir))
	if err != nil {
		return ""
	}
	text := strings.TrimSpace(string(log[min(size, int64(len(log))):]))
	if i := strings.LastIndex("\n"+text, "\nerror: "); i >= 0 {
		return text[i+len("error: "):]
	}
	for line := range strings.Lines(text) {
		if !strings.Contains(line, " INFO ") {
			return strings.TrimSpace(line)
		}
	}
	return ""
}

// Shutdown asks the daemon to stop. The next Connect starts it again.
func (c *Client) Shutdown() error {
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	return c.shutdown(ctx)
}

// shutdown does not use call, which would start a daemon to stop it.
func (c *Client) shutdown(ctx context.Context) error {
	return c.send(ctx, "POST", "/shutdown", nil, nil)
}

// Add files an issue.
func (c *Client) Add(project, author, text string) (issue.Issue, error) {
	return c.write("/add", api.Write{Project: project, Author: author, Text: text})
}

// Take gives an issue to author.
func (c *Client) Take(project string, number int, author string) (issue.Issue, error) {
	return c.write("/take", api.Write{Project: project, Number: number, Author: author})
}

// Note adds a note to an issue.
func (c *Client) Note(project string, number int, author, text string) (issue.Issue, error) {
	return c.write("/note", api.Write{Project: project, Number: number, Author: author, Text: text})
}

// Ask adds a question to an issue, which then waits for a person.
func (c *Client) Ask(project string, number int, author, text string) (issue.Issue, error) {
	return c.write("/ask", api.Write{Project: project, Number: number, Author: author, Text: text})
}

// Finish marks an issue as done.
func (c *Client) Finish(project string, number int, author string) (issue.Issue, error) {
	return c.write("/done", api.Write{Project: project, Number: number, Author: author})
}

// Move brings an issue to a state, whoever has it.
func (c *Client) Move(project string, number int, author string, to issue.State) (issue.Issue, error) {
	return c.write("/move", api.Write{Project: project, Number: number, Author: author, To: string(to)})
}

// Edit replaces the text of an issue.
func (c *Client) Edit(project string, number int, author, text string) (issue.Issue, error) {
	return c.write("/edit", api.Write{Project: project, Number: number, Author: author, Text: text})
}

// Delete hides an issue from everyone.
func (c *Client) Delete(project string, number int, author string) (issue.Issue, error) {
	return c.write("/delete", api.Write{Project: project, Number: number, Author: author})
}

// Undo undoes a revision, which is in the answer to what made it.
func (c *Client) Undo(project string, number, revision int, author string) (issue.Issue, error) {
	return c.write("/undo", api.Write{Project: project, Number: number, Revision: revision, Author: author})
}

func (c *Client) write(path string, in api.Write) (issue.Issue, error) {
	var out issue.Issue
	in.Text = issue.Clean(in.Text) // before JSON replaces invalid UTF-8 its own way
	err := c.call("POST", path, in, &out)
	return out, err
}

// Get returns an issue and its notes.
func (c *Client) Get(project string, number int) (issue.Full, error) {
	var out issue.Full
	query := url.Values{"project": {project}, "number": {strconv.Itoa(number)}}
	err := c.call("GET", "/show?"+query.Encode(), nil, &out)
	return out, err
}

// List returns the issues of a project, or of all of them if it is empty, that
// are in a state, or open if it is empty.
func (c *Client) List(project string, state issue.State) ([]issue.Issue, error) {
	var out []issue.Issue
	query := url.Values{"project": {project}, "state": {string(state)}}
	err := c.call("GET", "/list?"+query.Encode(), nil, &out)
	return out, err
}

// Watch calls changed when it starts to watch and after every change, until ctx
// ends. It connects again, and starts the daemon, as needed.
func (c *Client) Watch(ctx context.Context, changed func()) {
	for ctx.Err() == nil {
		if c.ensure("") == nil {
			c.watch(ctx, changed)
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
}

// watch returns when the connection ends, which Watch takes as a pause.
func (c *Client) watch(ctx context.Context, changed func()) {
	req, err := http.NewRequestWithContext(ctx, "GET", "http://i5/changes", nil)
	if err != nil {
		return
	}
	res, err := c.http.Do(req)
	if err != nil {
		return
	}
	defer res.Body.Close()
	for lines := bufio.NewScanner(res.Body); lines.Scan(); {
		changed()
	}
}

// call makes one request, and makes it again while the daemon stops before it
// could have done anything.
func (c *Client) call(method, path string, in, out any) error {
	for deadline := time.Now().Add(startTimeout); ; {
		ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
		err := c.send(ctx, method, path, in, out)
		cancel()
		var lost *url.Error // no answer, as opposed to an answer that says no
		if !errors.As(err, &lost) {
			return err
		}
		var network *net.OpError
		unsent := errors.As(err, &network) && network.Op == "dial"
		switch {
		case !unsent && method != "GET":
			return fmt.Errorf("the daemon stopped answering: %w. The change may have been saved or not: look with i5 list before you repeat it", lost.Err)
		case lost.Timeout() || time.Now().After(deadline):
			return fmt.Errorf("the daemon stopped answering: %w. Nothing was changed. Try again", lost.Err)
		}
		if err := c.ensure(""); err != nil {
			return err
		}
		time.Sleep(pause)
	}
}

// send makes one request. The host in the URL is a placeholder: every request
// goes to the unix socket.
func (c *Client) send(ctx context.Context, method, path string, in, out any) error {
	body := &bytes.Buffer{}
	if in != nil {
		if err := json.NewEncoder(body).Encode(in); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://i5"+path, body)
	if err != nil {
		return err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		failure := &api.Error{}
		if err := json.NewDecoder(res.Body).Decode(failure); err != nil {
			return fmt.Errorf("the daemon answered %s", res.Status)
		}
		return failure
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(res.Body).Decode(out)
}
