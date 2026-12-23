// Package importer converts non-KiCad PCB files (Altium, EasyEDA Std/Pro, Eagle, …)
// to .kicad_pcb with `kicad-cli pcb import`, so the rest of Probatio only deals with
// one board format.
package importer

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Formats.
const (
	KiCad      = "kicad"
	Altium     = "altium"
	EasyEDAStd = "easyeda-std"
	EasyEDAPro = "easyeda-pro"
	Eagle      = "eagle"
	Unknown    = ""
)

// Label is a human-readable format name.
func Label(f string) string {
	return map[string]string{KiCad: "KiCad", Altium: "Altium Designer", EasyEDAStd: "EasyEDA Std", EasyEDAPro: "EasyEDA Pro", Eagle: "Eagle"}[f]
}

var oleMagic = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}

// Detect identifies a PCB file by content first, extension second.
func Detect(name string, data []byte) string {
	ext := strings.ToLower(filepath.Ext(name))
	head := bytes.TrimSpace(data[:min(len(data), 4096)])
	switch {
	case bytes.HasPrefix(head, []byte("(kicad_pcb")):
		return KiCad
	case bytes.HasPrefix(data, oleMagic):
		// Altium binary PcbDoc is an OLE compound file (so were old .PcbDoc/.PrjPcb ZIPs).
		return Altium
	case ext == ".pcbdoc":
		return Altium
	case ext == ".brd" && bytes.Contains(head, []byte("<eagle")):
		return Eagle
	case ext == ".epro" || ext == ".eprj" || isZipWith(data, "project.json"):
		return EasyEDAPro
	case (ext == ".json" || ext == ".easyeda") && looksEasyEDAStd(head):
		return EasyEDAStd
	case ext == ".zip" && isZipWithExt(data, ".json"):
		return EasyEDAStd // EasyEDA Std "Export Source File" zip
	}
	return Unknown
}

func looksEasyEDAStd(head []byte) bool {
	return bytes.HasPrefix(head, []byte("{")) && (bytes.Contains(head, []byte(`"docType"`)) || bytes.Contains(head, []byte(`"editorVersion"`)))
}

func isZipWith(data []byte, member string) bool {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return false
	}
	for _, f := range zr.File {
		if filepath.Base(f.Name) == member {
			return true
		}
	}
	return false
}

func isZipWithExt(data []byte, ext string) bool {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return false
	}
	for _, f := range zr.File {
		if strings.EqualFold(filepath.Ext(f.Name), ext) {
			return true
		}
	}
	return false
}

// Result of a conversion.
type Result struct {
	Format   string   `json:"format"`
	PCB      []byte   `json:"-"`
	Messages []string `json:"messages,omitempty"` // warnings reported by the importer
	Tool     string   `json:"tool,omitempty"`
}

// ErrUnavailable means kicad-cli is missing (e.g. the slim Docker image).
var ErrUnavailable = errors.New("importing non-KiCad boards needs kicad-cli (use the 'kicad' Docker image or install KiCad 9+)")

// ErrUnsupported is returned for files that are not a recognised PCB.
var ErrUnsupported = errors.New("unsupported PCB file: upload a .kicad_pcb, Altium .PcbDoc, EasyEDA Std .json or EasyEDA Pro .epro")

// Converter runs kicad-cli.
type Converter struct {
	CLI     string
	Timeout time.Duration
	Version string
}

var errLineRe = regexp.MustCompile(`(?i)(error during import|no plugin found|unhandled exception|error loading|wrong file format)`)

// Convert returns .kicad_pcb bytes. KiCad files pass through unchanged.
func (c Converter) Convert(ctx context.Context, name string, data []byte) (*Result, error) {
	f := Detect(name, data)
	if f == KiCad {
		return &Result{Format: KiCad, PCB: data}, nil
	}
	if f == Unknown {
		return nil, ErrUnsupported
	}
	if c.CLI == "" {
		return nil, ErrUnavailable
	}
	dir, err := os.MkdirTemp("", "probatio-import-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	ext := map[string]string{Altium: ".PcbDoc", EasyEDAStd: ".json", EasyEDAPro: ".epro", Eagle: ".brd"}[f]
	if f == EasyEDAStd && strings.EqualFold(filepath.Ext(name), ".zip") {
		if data, err = firstJSONInZip(data); err != nil {
			return nil, err
		}
	}
	in := filepath.Join(dir, "board"+ext)
	out := filepath.Join(dir, "board.kicad_pcb")
	rep := filepath.Join(dir, "report.json")
	if err := os.WriteFile(in, data, 0o600); err != nil {
		return nil, err
	}
	args := []string{"pcb", "import", "-o", out, "--report-format", "json", "--report-file", rep}
	if f == Altium || f == Eagle {
		args = append(args, "--format", f) // auto-detection needs a hint for these
	}
	args = append(args, in)
	timeout := c.Timeout
	if timeout == 0 {
		timeout = 2 * time.Minute
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, c.CLI, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "HOME="+dir)
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	runErr := cmd.Run()
	if cctx.Err() == context.DeadlineExceeded {
		return nil, fmt.Errorf("%s import timed out after %s", Label(f), timeout)
	}
	log := strings.ReplaceAll(buf.String(), dir+string(os.PathSeparator), "")
	pcb, readErr := os.ReadFile(out)
	// kicad-cli exits 0 even when the import fails, so success = a valid board on disk.
	if readErr != nil || !bytes.HasPrefix(bytes.TrimSpace(pcb), []byte("(kicad_pcb")) {
		msg := firstErrorLine(log)
		if msg == "" && runErr != nil {
			msg = runErr.Error()
		}
		if msg == "" {
			msg = "no board was produced"
		}
		return nil, fmt.Errorf("%s import failed: %s", Label(f), msg)
	}
	res := &Result{Format: f, PCB: pcb, Tool: c.Version}
	res.Messages = reportMessages(rep, log)
	return res, nil
}

func firstJSONInZip(data []byte) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	for _, f := range zr.File {
		if strings.EqualFold(filepath.Ext(f.Name), ".json") && f.UncompressedSize64 < 64<<20 {
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			var b bytes.Buffer
			_, err = b.ReadFrom(rc)
			rc.Close()
			if err != nil {
				return nil, err
			}
			if looksEasyEDAStd(bytes.TrimSpace(b.Bytes()[:min(b.Len(), 4096)])) {
				return b.Bytes(), nil
			}
		}
	}
	return nil, errors.New("zip contains no EasyEDA Std PCB .json")
}

func firstErrorLine(log string) string {
	for _, l := range strings.Split(log, "\n") {
		l = strings.TrimSpace(l)
		if errLineRe.MatchString(l) {
			if i := strings.Index(l, "Error"); i > 0 && strings.Contains(l[:i], ":") && len(l[:i]) < 14 {
				l = l[i:] // drop "08:30:54 PM: " timestamps
			}
			if len(l) > 300 {
				l = l[:300] + "…"
			}
			return l
		}
	}
	return ""
}

// reportMessages extracts importer warnings from the JSON report (format varies
// between KiCad versions, so any string leaves are collected) or the console log.
func reportMessages(path, log string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] || len(out) >= 50 {
			return
		}
		seen[s] = true
		out = append(out, s)
	}
	if b, err := os.ReadFile(path); err == nil {
		var v any
		if json.Unmarshal(b, &v) == nil {
			var walk func(any, string)
			walk = func(x any, key string) {
				switch t := x.(type) {
				case map[string]any:
					for k, vv := range t {
						walk(vv, k)
					}
				case []any:
					for _, vv := range t {
						walk(vv, key)
					}
				case string:
					if k := strings.ToLower(key); k == "message" || k == "msg" || k == "text" || k == "description" {
						add(t)
					}
				}
			}
			walk(v, "")
		}
	}
	if len(out) == 0 {
		for _, l := range strings.Split(log, "\n") {
			ll := strings.ToLower(l)
			if strings.Contains(ll, "warning") || strings.Contains(ll, "not supported") || strings.Contains(ll, "ignored") || strings.Contains(ll, "skipped") {
				add(l)
			}
		}
	}
	return out
}
