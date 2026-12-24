package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	localStartTimeout = time.Minute // detecting KiCad and QEMU can take a while on a cold disk
	localRetryDelay   = 2 * time.Second
)

// localServer runs the probatio-server binary shipped with the app, on a free loopback port and with its
// database in dir. It starts on first use and again if it stops.
type localServer struct {
	bin string
	dir string

	mu      sync.Mutex
	proc    *localProc
	stopped bool
}

type localProc struct {
	url     *url.URL
	cmd     *exec.Cmd
	stdin   io.Closer // the server exits when this closes, also when the app crashes
	started time.Time
	ready   chan struct{} // closed once the server answers or has failed
	err     error         // why it failed; read after ready
	done    chan struct{} // closed when the process has ended
}

// findLocalServer returns nil when no server binary sits next to the app.
func findLocalServer(dir string) *localServer {
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	bin := filepath.Join(filepath.Dir(exe), "probatio-server")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if st, err := os.Stat(bin); err != nil || st.IsDir() {
		return nil
	}
	return &localServer{bin: bin, dir: dir}
}

// ensure returns the running server's address, starting it and waiting until it answers when needed.
func (l *localServer) ensure(ctx context.Context) (*url.URL, error) {
	p, err := l.current()
	if err != nil {
		return nil, err
	}
	select {
	case <-p.ready:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if p.err != nil {
		return nil, p.err
	}
	return p.url, nil
}

func (l *localServer) current() (*localProc, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stopped {
		return nil, errors.New("the app is closing")
	}
	if l.proc != nil {
		select {
		case <-l.proc.done:
			if l.proc.err != nil && time.Since(l.proc.started) < localRetryDelay {
				return l.proc, nil // it fails at once: do not start it for every request
			}
		default:
			return l.proc, nil
		}
	}
	p, err := l.start()
	if err != nil {
		return nil, fmt.Errorf("cannot start the built-in server: %w", err)
	}
	l.proc = p
	return p, nil
}

func (l *localServer) logPath() string { return filepath.Join(l.dir, "server.log") }

func (l *localServer) start() (*localProc, error) {
	if err := os.MkdirAll(l.dir, 0o755); err != nil {
		return nil, err
	}
	addr, err := freeAddr()
	if err != nil {
		return nil, err
	}
	logFile, err := os.Create(l.logPath())
	if err != nil {
		return nil, err
	}
	defer logFile.Close() // the child has its own handle

	cmd := exec.Command(l.bin)
	cmd.Dir = l.dir
	cmd.Env = append(os.Environ(),
		"ADDR="+addr,
		"DB_PATH="+filepath.Join(l.dir, "probatio.db"),
		"EXIT_WITH_PARENT=1",
		"LOG_FORMAT=text",
		"STATIC_DIR=",
	)
	cmd.Stdout, cmd.Stderr = logFile, logFile
	cmd.SysProcAttr = hiddenWindow()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &localProc{
		url:     &url.URL{Scheme: "http", Host: addr},
		cmd:     cmd,
		stdin:   stdin,
		started: time.Now(),
		ready:   make(chan struct{}),
		done:    make(chan struct{}),
	}
	go func() {
		_ = cmd.Wait()
		close(p.done)
	}()
	go l.awaitReady(p)
	return p, nil
}

func (l *localServer) awaitReady(p *localProc) {
	defer close(p.ready)
	c := http.Client{Timeout: 2 * time.Second}
	timeout := time.After(localStartTimeout)
	for {
		if res, err := c.Get(p.url.String() + "/api/health"); err == nil {
			res.Body.Close()
			if res.StatusCode == http.StatusOK {
				return
			}
		}
		select {
		case <-p.done:
			p.err = fmt.Errorf("the built-in server stopped: %s", lastLine(l.logPath()))
			return
		case <-timeout:
			p.err = fmt.Errorf("the built-in server did not start; see %s", l.logPath())
			p.stop()
			return
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// stop ends the server for good. It is safe on nil, for builds without one.
func (l *localServer) stop() {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.stopped = true
	p := l.proc
	l.mu.Unlock()
	if p != nil {
		p.stop()
	}
}

func (p *localProc) stop() {
	_ = p.stdin.Close()
	select {
	case <-p.done:
	case <-time.After(10 * time.Second):
		_ = p.cmd.Process.Kill()
		<-p.done
	}
}

func freeAddr() (string, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	defer ln.Close()
	return ln.Addr().String(), nil
}

func lastLine(path string) string {
	data, _ := os.ReadFile(path)
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if s := strings.TrimSpace(lines[len(lines)-1]); s != "" {
		return s
	}
	return "see " + path
}
