// Package daemon is the only process that opens the database. It serves
// clients over a unix socket and never touches the network.
package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/gustavofsantos/issues/internal/api"
	"github.com/gustavofsantos/issues/internal/issue"
	"github.com/gustavofsantos/issues/internal/store"
)

// IdleTimeout is how long the daemon stays up with no requests.
const IdleTimeout = 30 * time.Minute

const (
	// maxBody is far above a text of the maximum size in JSON.
	maxBody = 1 << 20
	// maxSocketPath is the limit on macOS, the smallest of all.
	maxSocketPath = 103
	// lockTimeout is how long to wait for a daemon that is stopping.
	lockTimeout = 5 * time.Second
	// stopTimeout is how long to wait for the requests in progress.
	stopTimeout = 5 * time.Second
)

// Run serves dir until it is told to stop, receives a signal or is idle. It
// returns nil right away if another daemon is already serving dir.
func Run(dir string, idle time.Duration) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	socket := api.Socket(dir)
	if len(socket) > maxSocketPath {
		return fmt.Errorf("the path %s is too long for a socket. Set ISSUES_DIR to a shorter one", socket)
	}
	lock, err := acquire(dir, socket)
	if lock == nil {
		return err
	}
	defer lock.Close()
	st, err := store.Open(api.Database(dir))
	if err != nil {
		return err
	}
	defer st.Close()

	// Holding the lock proves that any socket here is a leftover.
	if err := os.Remove(socket); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	ln, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	if err := os.Chmod(socket, 0o600); err != nil {
		ln.Close()
		return err
	}

	d := &daemon{dir: dir, store: st, build: api.Build(), stop: make(chan struct{}), watchers: map[chan struct{}]bool{}, lastSeen: time.Now()}
	srv := &http.Server{Handler: d.handler()}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	slog.Info("started", "pid", os.Getpid())

	reason, err := d.wait(served, idle)
	if err != nil {
		return err
	}
	slog.Info("stopping", "reason", reason)
	d.stopOnce.Do(func() { close(d.stop) }) // ends the watchers, which Shutdown waits for
	ctx, cancel := context.WithTimeout(context.Background(), stopTimeout)
	defer cancel()
	return srv.Shutdown(ctx)
}

// acquire makes this process the only daemon of dir. It waits for one that is
// stopping, and returns nil if one is serving.
func acquire(dir, socket string) (*os.File, error) {
	deadline := time.Now().Add(lockTimeout)
	for {
		lock, err := tryLock(filepath.Join(dir, "daemon.lock"))
		if err == nil {
			return lock, nil
		}
		if file := (*os.PathError)(nil); errors.As(err, &file) {
			return nil, err // the file did not open, so waiting does not help
		}
		if conn, err := net.Dial("unix", socket); err == nil {
			conn.Close()
			return nil, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("another i5 daemon holds %s but does not answer (%w). Stop that process and try again", dir, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// tryLock takes the lock at path without waiting. The system releases it when
// the process ends, however it ends.
func tryLock(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

type daemon struct {
	dir      string
	store    *store.Store
	build    string
	stop     chan struct{}
	stopOnce sync.Once

	mu       sync.Mutex
	active   int // requests in progress, watchers included
	lastSeen time.Time
	watchers map[chan struct{}]bool
}

// wait returns why the daemon must stop, once there is a reason.
func (d *daemon) wait(served <-chan error, idle time.Duration) (reason string, err error) {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	tick := time.NewTicker(max(idle/10, time.Millisecond))
	defer tick.Stop()
	for {
		select {
		case err := <-served:
			return "", err
		case s := <-signals:
			return s.String(), nil
		case <-d.stop:
			return "asked to", nil
		case <-tick.C:
			if d.idleFor() >= idle {
				return "idle", nil
			}
		}
	}
}

func (d *daemon) idleFor() time.Duration {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.active > 0 {
		return 0
	}
	return time.Since(d.lastSeen)
}

func (d *daemon) count(n int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.active += n
	d.lastSeen = time.Now()
}

func (d *daemon) handler() http.Handler {
	mux := http.NewServeMux()
	read := func(pattern string, h func(*http.Request) (any, error)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) { d.respond(w, r, h) })
	}
	write := func(pattern string, h func(api.Write) (issue.Issue, error)) {
		read(pattern, func(r *http.Request) (any, error) {
			var in api.Write
			body := json.NewDecoder(http.MaxBytesReader(nil, r.Body, maxBody))
			body.DisallowUnknownFields()
			if err := body.Decode(&in); err != nil {
				return nil, issue.Errorf("bad request: %v", err)
			}
			out, err := h(in)
			if err == nil {
				d.changed()
			}
			return out, err
		})
	}

	read("GET /health", func(*http.Request) (any, error) { return api.Health{Build: d.build}, nil })
	read("GET /list", func(r *http.Request) (any, error) {
		return d.store.List(r.URL.Query().Get("project"), issue.State(r.URL.Query().Get("state")))
	})
	read("GET /show", func(r *http.Request) (any, error) {
		number, err := strconv.Atoi(r.URL.Query().Get("number"))
		if err != nil {
			return nil, issue.Errorf("bad request: the number of the issue is missing")
		}
		return d.store.Get(r.URL.Query().Get("project"), number)
	})
	write("POST /add", func(in api.Write) (issue.Issue, error) { return d.store.Add(in.Project, in.Author, in.Text) })
	write("POST /take", func(in api.Write) (issue.Issue, error) { return d.store.Take(in.Project, in.Number, in.Author) })
	write("POST /note", func(in api.Write) (issue.Issue, error) {
		return d.store.Note(in.Project, in.Number, in.Author, in.Text)
	})
	write("POST /ask", func(in api.Write) (issue.Issue, error) {
		return d.store.Ask(in.Project, in.Number, in.Author, in.Text)
	})
	write("POST /done", func(in api.Write) (issue.Issue, error) { return d.store.Finish(in.Project, in.Number, in.Author) })
	write("POST /move", func(in api.Write) (issue.Issue, error) {
		return d.store.Move(in.Project, in.Number, in.Author, issue.State(in.To))
	})
	write("POST /edit", func(in api.Write) (issue.Issue, error) {
		return d.store.Edit(in.Project, in.Number, in.Author, in.Text)
	})
	write("POST /delete", func(in api.Write) (issue.Issue, error) { return d.store.Delete(in.Project, in.Number, in.Author) })
	write("POST /undo", func(in api.Write) (issue.Issue, error) {
		return d.store.Undo(in.Project, in.Number, in.Revision, in.Author)
	})
	mux.HandleFunc("GET /changes", d.watch)
	read("POST /shutdown", func(*http.Request) (any, error) {
		d.stopOnce.Do(func() { close(d.stop) })
		return nil, nil
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.count(1)
		defer d.count(-1)
		mux.ServeHTTP(w, r)
	})
}

// watch sends one line each time something changes, until either side leaves.
// It carries no content: who watches reads again what it shows.
func (d *daemon) watch(w http.ResponseWriter, r *http.Request) {
	changes := make(chan struct{}, 1)
	d.mu.Lock()
	d.watchers[changes] = true
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		delete(d.watchers, changes)
		d.mu.Unlock()
	}()
	out := http.NewResponseController(w)
	for {
		// The first line tells the client that it will miss nothing from here on.
		if _, err := w.Write([]byte("\n")); err != nil || out.Flush() != nil {
			return
		}
		select {
		case <-changes:
		case <-r.Context().Done():
			return
		case <-d.stop:
			return
		}
	}
}

func (d *daemon) changed() {
	d.mu.Lock()
	defer d.mu.Unlock()
	for watcher := range d.watchers {
		select {
		case watcher <- struct{}{}:
		default: // it has one to read already
		}
	}
}

var errPanic = errors.New("the request panicked")

// try turns a panic into an error. Without an answer, the client would make
// the same request again.
func try(r *http.Request, h func(*http.Request) (any, error)) (v any, err error) {
	defer func() {
		if p := recover(); p != nil {
			// Only what the runtime says is known to have no content.
			reason := fmt.Sprintf("%T", p)
			if failure, ok := p.(runtime.Error); ok {
				reason = failure.Error()
			}
			slog.Error("request panicked", "route", r.Pattern, "reason", reason, "stack", string(debug.Stack()))
			v, err = nil, errPanic
		}
	}()
	return h(r)
}

func (d *daemon) respond(w http.ResponseWriter, r *http.Request, h func(*http.Request) (any, error)) {
	v, err := try(r, h)
	status := http.StatusOK
	if err != nil {
		var rule *issue.Error
		message := err.Error()
		switch {
		case errors.As(err, &rule):
			status = http.StatusUnprocessableEntity
		case errors.Is(err, errPanic): // already logged
			status = http.StatusInternalServerError
			message = fmt.Sprintf("i5 has a defect that this request found. Report it with the end of %s", api.Log(d.dir))
		default:
			status = http.StatusInternalServerError
			message = fmt.Sprintf("%s failed: %v", api.Database(d.dir), err)
			// The pattern, not the URL: a URL has the name of a project.
			slog.Error("request failed", "route", r.Pattern, "error", err)
		}
		if status == http.StatusInternalServerError && r.Method != http.MethodGet {
			message += ". Nothing was saved."
		}
		v = api.Error{Message: message}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Error("answer not sent", "route", r.Pattern, "error", err)
	}
}
