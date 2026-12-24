package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const defaultServer = "http://localhost:8080"

// backend is the Probatio server the app talks to: the one shipped with the app, or another one.
type backend struct {
	local  *localServer // nil when the app was built without its server
	path   string       // settings file
	client *http.Client

	mu   sync.RWMutex
	base *url.URL // nil: the app's own server
}

type settings struct {
	Server string `json:"server"` // empty: the app's own server
}

func configPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, "Probatio", "settings.json")
}

// newBackend picks override, then the saved server, then local, then defaultServer. It always returns a usable backend;
// the error reports settings that were ignored.
func newBackend(path, override string, local *localServer) (*backend, error) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DialContext = (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	// The server converts Altium/EasyEDA boards during the upload; it gives up after 2 minutes itself.
	tr.ResponseHeaderTimeout = 3 * time.Minute
	b := &backend{
		local: local,
		path:  path,
		client: &http.Client{
			Transport:     tr,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	if local == nil {
		b.base, _ = parseServer(defaultServer)
	}

	raw := override
	if raw == "" {
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			return b, nil
		}
		if err != nil {
			return b, err
		}
		var s settings
		if err := json.Unmarshal(data, &s); err != nil {
			return b, fmt.Errorf("%s: %w", path, err)
		}
		if s.Server == "" {
			return b, nil
		}
		raw = s.Server
	}
	u, err := parseServer(raw)
	if err != nil {
		return b, err
	}
	b.base = u
	return b, nil
}

// parseServer accepts "host", "host:port" or an http(s) URL, optionally with a path prefix.
func parseServer(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("server address is empty")
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid server address: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("server address must start with http:// or https://, not %s://", u.Scheme)
	}
	if u.Hostname() == "" {
		return nil, errors.New("server address has no host")
	}
	if u.User != nil {
		return nil, errors.New("user names and passwords in the server address are not supported")
	}
	return &url.URL{Scheme: u.Scheme, Host: u.Host, Path: strings.TrimRight(u.Path, "/")}, nil
}

// isLocal tells whether the app's own server is in use.
func (b *backend) isLocal() bool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.base == nil
}

// server returns the address to use, starting the app's own server and waiting for it when needed.
func (b *backend) server(ctx context.Context) (*url.URL, error) {
	b.mu.RLock()
	base := b.base
	b.mu.RUnlock()
	if base != nil {
		return base, nil
	}
	return b.local.ensure(ctx)
}

// use switches to u, or to the app's own server when u is nil, and remembers it for the next start.
func (b *backend) use(u *url.URL) error {
	b.mu.Lock()
	b.base = u
	b.mu.Unlock()
	var s settings
	if u != nil {
		s.Server = u.String()
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(b.path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(b.path, data, 0o644)
}

// check reports why u is not a reachable, healthy Probatio server.
func (b *backend) check(ctx context.Context, u *url.URL) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.JoinPath("/api/health").String(), nil)
	if err != nil {
		return err
	}
	res, err := b.client.Do(req)
	if err != nil {
		return rootCause(err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 && res.StatusCode < 400 {
		// Followed redirects turn uploads into GETs, so ask for the final address instead.
		return fmt.Errorf("the server redirects to %s: use that address", res.Header.Get("Location"))
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("the server answered %s", res.Status)
	}
	var h struct{ Status string }
	if json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&h) != nil || h.Status != "ok" {
		return errors.New("this is not a Probatio server")
	}
	return nil
}

// rootCause drops the `Get "http://…":` prefix, which repeats the address the UI already shows.
func rootCause(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// middleware forwards /api to the server and lets the UI's client-side routes survive a reload.
func (b *backend) middleware(next http.Handler) http.Handler {
	proxy := b.proxy()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		switch {
		case strings.HasPrefix(p, "/api/"):
			u, err := b.server(r.Context())
			if err != nil {
				unreachable(w, r, err.Error())
				return
			}
			proxy.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), targetKey{}, u)))
			return
		case isRoute(p):
			r = r.Clone(r.Context())
			r.URL.Path = "/"
		}
		next.ServeHTTP(w, r)
	})
}

// isRoute tells UI routes such as /runs/12 from files, Wails' own endpoints and Vite's /@ modules.
func isRoute(p string) bool {
	return p != "/" && path.Ext(p) == "" && !strings.HasPrefix(p, "/wails") && !strings.HasPrefix(p, "/@")
}

// targetKey holds the *url.URL a request goes to.
type targetKey struct{}

func unreachable(w http.ResponseWriter, r *http.Request, msg string) {
	if r.Context().Err() != nil {
		return // the page went away
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadGateway)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg, "code": "server_unreachable"})
}

func (b *backend) proxy() http.Handler {
	return &httputil.ReverseProxy{
		Transport: b.client.Transport,
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(r.In.Context().Value(targetKey{}).(*url.URL))
			// Webviews do not decompress responses from an app's own scheme. Without this header Go's
			// transport negotiates gzip with the server and hands over plain bytes.
			r.Out.Header.Del("Accept-Encoding")
			// wails:// means nothing to the server or to a proxy in front of it.
			r.Out.Header.Del("Origin")
			r.Out.Header.Del("Referer")
			for k := range r.Out.Header {
				if strings.HasPrefix(k, "X-Wails-") {
					r.Out.Header.Del(k)
				}
			}
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			unreachable(w, r, fmt.Sprintf("cannot reach the Probatio server at %s: %v", r.Context().Value(targetKey{}), err))
		},
	}
}

// download saves an API resource to dst. dst is only replaced once the whole file has arrived.
func (b *backend) download(ctx context.Context, apiPath, dst string) (err error) {
	u, err := b.server(ctx)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.JoinPath(apiPath).String(), nil)
	if err != nil {
		return err
	}
	res, err := b.client.Do(req)
	if err != nil {
		return rootCause(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("the server answered %s", res.Status)
	}
	f, err := os.CreateTemp(filepath.Dir(dst), ".probatio-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(f.Name())
		}
	}()
	if _, err = io.Copy(f, res.Body); err != nil {
		return err
	}
	if err = f.Chmod(0o644); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), dst)
}
