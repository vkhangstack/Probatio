// Command server runs the Probatio API, the simulation workers and (optionally) the built UI.
//
// Configuration (environment):
//
//	ADDR               listen address              (default :8080)
//	DB_PATH            SQLite database file        (default ./data/probatio.db)
//	STATIC_DIR         built web UI to serve       (default: none, API only)
//	WORKERS            parallel simulation workers (default 2)
//	EXIT_WITH_PARENT   1: shut down when stdin closes, i.e. when the desktop app that started it is gone
//	LOG_FORMAT         text | json                 (default text)
//	KICAD_CLI          kicad-cli binary            (auto-detected)
//	KICAD_3DMODEL_DIR  KiCad 3D model library      (auto-detected)
//	QEMU_XTENSA        Espressif QEMU for firmware (auto-detected)
//
// Subcommands:
//
//	server healthcheck          exit 0 if the server at ADDR answers /api/health (for Docker HEALTHCHECK)
//	server backup <file.db>     write a consistent snapshot of the database
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"boardcheck/internal/api"
	"boardcheck/internal/db"
	"boardcheck/internal/fwsim"
	"boardcheck/internal/importer"
	"boardcheck/internal/model3d"
	"boardcheck/internal/store"
	"boardcheck/internal/worker"
)

// version is set at build time with -ldflags "-X main.version=…".
var version = "dev"

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "healthcheck":
			os.Exit(healthcheck())
		case "backup":
			os.Exit(backup())
		case "version", "--version":
			fmt.Println(version)
			return
		case "-h", "--help", "help":
			fmt.Println("usage: server [healthcheck | backup <file.db>]")
			return
		}
	}

	var handler slog.Handler = slog.NewTextHandler(os.Stdout, nil)
	if env("LOG_FORMAT", "text") == "json" {
		handler = slog.NewJSONHandler(os.Stdout, nil)
	}
	log := slog.New(handler)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if env("EXIT_WITH_PARENT", "") == "1" {
		go func() {
			_, _ = io.Copy(io.Discard, os.Stdin)
			stop()
		}()
	}

	dbPath := env("DB_PATH", filepath.Join("data", "probatio.db"))
	addr := env("ADDR", ":8080")
	conn, err := db.Open(ctx, dbPath)
	if err != nil {
		log.Error("database", "err", err)
		os.Exit(1)
	}
	defer conn.Close()
	applied, err := db.Migrate(ctx, conn)
	if err != nil {
		log.Error("migrate", "err", err)
		os.Exit(1)
	}
	log.Info("starting probatio", "version", version)
	log.Info("database ready", "path", dbPath, "migrations_applied", applied)

	wk := worker.New(conn, log)
	if n, err := strconv.Atoi(env("WORKERS", "2")); err == nil && n > 0 {
		wk.Workers = n
	}
	wk.Sim = fwsim.Detect(ctx)
	if wk.Sim.Available() {
		log.Info("ESP32 firmware simulation enabled", "qemu", wk.Sim.QEMU)
	} else {
		log.Warn("ESP32 QEMU not found: uploaded ESP32 firmware is checked but not run (set QEMU_XTENSA)")
	}
	wk.Start(ctx)

	m3 := model3d.Config{}.Detect()
	if m3.Available() {
		log.Info("3d export enabled", "kicad-cli", m3.CLI, "models", m3.ModelDir)
	} else {
		log.Warn("kicad-cli not found: realistic 3D models disabled (set KICAD_CLI / KICAD_3DMODEL_DIR)")
	}
	models := model3d.NewService(m3, store.New(conn), log)

	var static http.Handler
	if dir := env("STATIC_DIR", ""); dir != "" {
		static = spa(dir)
	}
	srv := &http.Server{
		Addr:              addr,
		Handler:           api.New(conn, log, wk.Wake, static, models).WithImporter(importer.Converter{CLI: m3.CLI, Version: m3.Version(ctx)}).WithFirmwareSim(wk.Sim.Available()).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       2 * time.Minute,
		WriteTimeout:      2 * time.Minute,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
	}
	go func() {
		<-ctx.Done()
		log.Info("shutting down")
		sctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	log.Info("listening", "addr", addr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("http", "err", err)
		os.Exit(1)
	}
}

func healthcheck() int {
	addr := env("ADDR", ":8080")
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	c := http.Client{Timeout: 3 * time.Second}
	res, err := c.Get("http://" + addr + "/api/health")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		fmt.Fprintln(os.Stderr, "status", res.StatusCode)
		return 1
	}
	return 0
}

func backup() int {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "usage: server backup <file.db>")
		return 2
	}
	ctx := context.Background()
	conn, err := db.Open(ctx, env("DB_PATH", filepath.Join("data", "probatio.db")))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer conn.Close()
	if err := db.Backup(ctx, conn, os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println("backup written to", os.Args[2])
	return 0
}

// spa serves files from dir and falls back to index.html for client routes.
// Hashed assets are cached for a year; index.html is always revalidated.
func spa(dir string) http.Handler {
	fs := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := filepath.Join(dir, filepath.Clean("/"+r.URL.Path))
		if st, err := os.Stat(p); err != nil || st.IsDir() {
			w.Header().Set("Cache-Control", "no-cache")
			http.ServeFile(w, r, filepath.Join(dir, "index.html"))
			return
		}
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		fs.ServeHTTP(w, r)
	})
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
