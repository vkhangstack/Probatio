package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// buildServer builds the real backend, as `wails3 build` does.
func buildServer(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "probatio-server.exe")
	cmd := exec.Command("go", "build", "-o", bin, "./cmd/server")
	cmd.Dir = "../backend"
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return bin
}

func TestLocalServer(t *testing.T) {
	bin, dir := buildServer(t), filepath.Join(t.TempDir(), "Probatio")
	l := &localServer{bin: bin, dir: dir}
	t.Cleanup(l.stop)
	b, err := newBackend(filepath.Join(dir, "settings.json"), "", l)
	if err != nil {
		t.Fatal(err)
	}
	d := &Desktop{backend: b}
	ctx := context.Background()

	// The first request starts the server and waits for it.
	h := b.middleware(nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/api/projects", strings.NewReader(`{"name":"kept"}`)))
	if w.Code != 201 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	st := d.Server(ctx)
	if !st.OK || !st.Local || !st.LocalAvailable || !strings.HasPrefix(st.URL, "http://127.0.0.1:") {
		t.Fatalf("%+v", st)
	}

	// Another server, and back to the built-in one.
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `{"status":"ok"}`) }))
	defer other.Close()
	if st, err := d.SetServer(ctx, other.URL); err != nil || st.Local || !st.LocalAvailable || st.URL != other.URL {
		t.Fatalf("%+v, %v", st, err)
	}
	if st, err := d.SetServer(ctx, ""); err != nil || !st.Local {
		t.Fatalf("%+v, %v", st, err)
	}

	// A crash is recovered on the next request, with the data still there.
	first := l.proc
	_ = first.cmd.Process.Kill()
	<-first.done
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/api/projects", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"kept"`) {
		t.Fatalf("after a crash: %d %s", w.Code, w.Body)
	}

	// The server ends by itself when the app's end of the pipe closes, as it does when the app dies.
	second := l.proc
	_ = second.stdin.Close()
	select {
	case <-second.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the server outlived the app")
	}
	if !second.cmd.ProcessState.Success() {
		t.Fatal(second.cmd.ProcessState)
	}

	l.stop()
	if _, err := l.ensure(ctx); err == nil {
		t.Fatal("restarted while the app is closing")
	}
}

func TestLocalServerFails(t *testing.T) {
	bin, dir := buildServer(t), t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "probatio.db"), 0o755); err != nil { // not a database
		t.Fatal(err)
	}
	l := &localServer{bin: bin, dir: dir}
	t.Cleanup(l.stop)
	if _, err := l.ensure(context.Background()); err == nil || !strings.Contains(err.Error(), "database") {
		t.Fatalf("got %v", err)
	}
}
