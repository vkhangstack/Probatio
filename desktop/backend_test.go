package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testBackend(t *testing.T, server string) *backend {
	t.Helper()
	b, err := newBackend(filepath.Join(t.TempDir(), "cfg", "settings.json"), server, nil)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func addr(t *testing.T, b *backend) string {
	t.Helper()
	u, err := b.server(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return u.String()
}

func TestParseServer(t *testing.T) {
	for in, want := range map[string]string{
		"localhost:8080":             "http://localhost:8080",
		" 192.168.1.5 ":              "http://192.168.1.5",
		"https://lab.example/prob/":  "https://lab.example/prob",
		"http://h:1/a?x=1#fragment":  "http://h:1/a",
		"":                           "",
		"ftp://h":                    "",
		"http://":                    "",
		"http://user:secret@host:80": "",
	} {
		u, err := parseServer(in)
		if want == "" {
			if err == nil {
				t.Errorf("%q: accepted as %s", in, u)
			}
			continue
		}
		if err != nil || u.String() != want {
			t.Errorf("%q: got %v, %v; want %s", in, u, err, want)
		}
	}
}

func TestSettings(t *testing.T) {
	b := testBackend(t, "")
	if got := addr(t, b); got != defaultServer {
		t.Fatalf("default server %s", got)
	}
	u, _ := parseServer("http://lab:9000")
	if err := b.use(u); err != nil {
		t.Fatal(err)
	}
	again, err := newBackend(b.path, "", nil)
	if err != nil || addr(t, again) != "http://lab:9000" {
		t.Fatalf("saved server: %v, %v", addr(t, again), err)
	}
	if o, _ := newBackend(b.path, "http://other", nil); addr(t, o) != "http://other" {
		t.Fatalf("override ignored: %v", addr(t, o))
	}
	if err := os.WriteFile(b.path, []byte("{broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	if bad, err := newBackend(b.path, "", nil); err == nil || addr(t, bad) != defaultServer {
		t.Fatalf("broken settings: %v, %v", addr(t, bad), err)
	}
}

func TestProxy(t *testing.T) {
	var got *http.Request
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		body, _ = io.ReadAll(r.Body)
		if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			w.Header().Set("Content-Encoding", "gzip")
			gz := gzip.NewWriter(w)
			_, _ = gz.Write([]byte("glTF"))
			_ = gz.Close()
			return
		}
		_, _ = w.Write([]byte("plain"))
	}))
	defer srv.Close()

	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "asset "+r.URL.Path) })
	h := testBackend(t, srv.URL+"/prefix").middleware(next)

	req := httptest.NewRequest("POST", "wails://wails/api/revisions/3/model.glb?v=1", strings.NewReader("payload"))
	req.Header.Set("Accept-Encoding", "gzip, deflate, br")
	req.Header.Set("Origin", "wails://wails")
	req.Header.Set("X-Wails-Window-Id", "1")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Body.String() != "glTF" || w.Header().Get("Content-Encoding") != "" {
		t.Errorf("response not decompressed: %q %v", w.Body, w.Header())
	}
	if got.URL.String() != "/prefix/api/revisions/3/model.glb?v=1" || string(body) != "payload" || got.Method != "POST" {
		t.Errorf("forwarded %s %s %q", got.Method, got.URL, body)
	}
	if got.Header.Get("Origin") != "" || got.Header.Get("X-Wails-Window-Id") != "" || "http://"+got.Host != srv.URL {
		t.Errorf("headers leaked: host %s %v", got.Host, got.Header)
	}

	for path, want := range map[string]string{
		"/": "asset /", "/runs/12": "asset /", "/guide": "asset /",
		"/assets/index-abc.js": "asset /assets/index-abc.js", "/wails/runtime": "asset /wails/runtime",
		"/@vite/client": "asset /@vite/client",
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Body.String() != want {
			t.Errorf("%s: got %q, want %q", path, w.Body, want)
		}
	}
}

func TestProxyServerDown(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	w := httptest.NewRecorder()
	testBackend(t, srv.URL).middleware(nil).ServeHTTP(w, httptest.NewRequest("GET", "/api/projects", nil))
	var e struct{ Error, Code string }
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil || w.Code != 502 || e.Code != "server_unreachable" || !strings.Contains(e.Error, srv.URL) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestSetServerChecksFirst(t *testing.T) {
	serve := func(status int, body string) string {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", "https://elsewhere/")
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
		}))
		t.Cleanup(s.Close)
		return s.URL
	}
	d := &Desktop{backend: testBackend(t, "")}
	for _, bad := range []string{serve(200, "<html>router login</html>"), serve(301, ""), serve(503, `{"error":"x"}`)} {
		if _, err := d.SetServer(context.Background(), bad); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	if addr(t, d.backend) != defaultServer {
		t.Fatal("a rejected server was kept")
	}
	good := serve(200, `{"status":"ok"}`)
	if st, err := d.SetServer(context.Background(), good); err != nil || !st.OK || addr(t, d.backend) != good {
		t.Fatalf("%+v, %v", st, err)
	}
}

func TestSaveRevisionFile(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/revisions/4/files/9" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte("(kicad_pcb)"))
	}))
	defer srv.Close()
	dst := filepath.Join(t.TempDir(), "board.kicad_pcb")
	var suggested string
	d := &Desktop{backend: testBackend(t, srv.URL), pickSavePath: func(n string) (string, error) { suggested = n; return dst, nil }}

	if p, err := d.SaveRevisionFile(context.Background(), 4, 9, "../x/board.kicad_pcb"); err != nil || p != dst || suggested != "board.kicad_pcb" {
		t.Fatalf("%q %q %v", p, suggested, err)
	}
	// A failed download must not destroy the file that is already there.
	if _, err := d.SaveRevisionFile(context.Background(), 4, 10, "board.kicad_pcb"); err == nil {
		t.Fatal("404 saved as a file")
	}
	if got, _ := os.ReadFile(dst); !bytes.Equal(got, []byte("(kicad_pcb)")) {
		t.Fatalf("file is now %q", got)
	}
	d.pickSavePath = func(string) (string, error) { return "", nil }
	if p, err := d.SaveRevisionFile(context.Background(), 4, 9, "a"); p != "" || err != nil {
		t.Fatalf("cancel: %q %v", p, err)
	}
}
