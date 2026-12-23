// Package model3d renders a realistic 3D model (binary glTF) of a board with
// kicad-cli and the official KiCad 3D library: the real STEP models of every
// footprint, copper, pads, vias, soldermask and silkscreen.
package model3d

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Config locates the KiCad tools. Empty fields are auto-detected.
type Config struct {
	CLI      string        // kicad-cli binary
	ModelDir string        // KiCad 3dmodels directory
	Timeout  time.Duration // per export
}

// Result is one export.
type Result struct {
	GLB     []byte
	SHA256  string
	Missing []string // reference designators whose 3D model was not found
	Log     string
	Tool    string
}

// ErrUnavailable means kicad-cli is not installed.
var ErrUnavailable = errors.New("kicad-cli not found: install KiCad or set KICAD_CLI")

var cliCandidates = []string{
	"/Applications/KiCad/KiCad.app/Contents/MacOS/kicad-cli",
	"/usr/bin/kicad-cli",
	"/usr/local/bin/kicad-cli",
	`C:\Program Files\KiCad\10.0\bin\kicad-cli.exe`,
	`C:\Program Files\KiCad\9.0\bin\kicad-cli.exe`,
}

var modelDirCandidates = []string{
	"/Applications/KiCad/KiCad.app/Contents/SharedSupport/3dmodels",
	"/usr/share/kicad/3dmodels",
	"/usr/local/share/kicad/3dmodels",
	`C:\Program Files\KiCad\10.0\share\kicad\3dmodels`,
	`C:\Program Files\KiCad\9.0\share\kicad\3dmodels`,
}

// Detect fills empty fields from env vars and well-known install paths.
func (c Config) Detect() Config {
	if c.CLI == "" {
		c.CLI = os.Getenv("KICAD_CLI")
	}
	if c.CLI == "" {
		if p, err := exec.LookPath("kicad-cli"); err == nil {
			c.CLI = p
		}
	}
	if c.CLI == "" {
		for _, p := range cliCandidates {
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				c.CLI = p
				break
			}
		}
	}
	if c.ModelDir == "" {
		c.ModelDir = os.Getenv("KICAD_3DMODEL_DIR")
	}
	if c.ModelDir == "" {
		for _, p := range modelDirCandidates {
			if st, err := os.Stat(p); err == nil && st.IsDir() {
				c.ModelDir = p
				break
			}
		}
	}
	if c.Timeout == 0 {
		c.Timeout = 3 * time.Minute
	}
	return c
}

// Available reports whether exports can run.
func (c Config) Available() bool { return c.CLI != "" }

// Version returns the kicad-cli version string.
func (c Config) Version(ctx context.Context) string {
	if c.CLI == "" {
		return ""
	}
	out, err := exec.CommandContext(ctx, c.CLI, "version").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

var missingRe = regexp.MustCompile(`Could not add 3D model for ([^.\s]+)\.`)

// Export renders pcb (contents of a .kicad_pcb) into a GLB.
func (c Config) Export(ctx context.Context, pcb []byte) (*Result, error) {
	if c.CLI == "" {
		return nil, ErrUnavailable
	}
	dir, err := os.MkdirTemp("", "boardcheck-3d-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	in := filepath.Join(dir, "board.kicad_pcb")
	out := filepath.Join(dir, "board.glb")
	if err := os.WriteFile(in, pcb, 0o600); err != nil {
		return nil, err
	}
	args := []string{"pcb", "export", "glb",
		"--include-tracks", "--include-pads", "--include-zones",
		"--include-silkscreen", "--include-soldermask",
		"--no-dnp", "-f", "-o", out}
	if c.ModelDir != "" {
		// Footprints refer to the library through a versioned variable; map every version to the installed library.
		for v := 5; v <= 12; v++ {
			args = append(args, "-D", fmt.Sprintf("KICAD%d_3DMODEL_DIR=%s", v, c.ModelDir))
		}
		args = append(args, "-D", "KISYS3DMOD="+c.ModelDir)
	}
	args = append(args, in)
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.CLI, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "HOME="+dir) // keep kicad-cli from touching the user's config
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	runErr := cmd.Run()
	log := cleanLog(buf.String(), dir)
	if ctx.Err() == context.DeadlineExceeded {
		return nil, fmt.Errorf("kicad-cli timed out after %s", c.Timeout)
	}
	glb, err := os.ReadFile(out)
	if err != nil || len(glb) < 20 || string(glb[:4]) != "glTF" {
		if runErr != nil {
			return &Result{Log: log}, fmt.Errorf("kicad-cli failed: %v", runErr)
		}
		return &Result{Log: log}, errors.New("kicad-cli produced no GLB")
	}
	sum := sha256.Sum256(glb)
	res := &Result{GLB: glb, SHA256: hex.EncodeToString(sum[:]), Log: log, Tool: c.Version(context.Background())}
	seen := map[string]bool{}
	for _, m := range missingRe.FindAllStringSubmatch(log, -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			res.Missing = append(res.Missing, m[1])
		}
	}
	sort.Strings(res.Missing)
	return res, nil
}

// cleanLog drops macOS noise and temp paths, and caps the size.
func cleanLog(s, dir string) string {
	var lines []string
	for _, l := range strings.Split(s, "\n") {
		if strings.Contains(l, "NSCocoaErrorDomain") || strings.TrimSpace(l) == "" {
			continue
		}
		lines = append(lines, strings.ReplaceAll(l, dir+string(os.PathSeparator), ""))
	}
	out := strings.Join(lines, "\n")
	if len(out) > 8000 {
		out = out[:8000] + "\n…"
	}
	return out
}
