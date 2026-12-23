package importer

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func zipOf(files map[string]string) []byte {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for n, c := range files {
		f, _ := w.Create(n)
		_, _ = f.Write([]byte(c))
	}
	w.Close()
	return b.Bytes()
}

func TestDetect(t *testing.T) {
	cases := []struct {
		name string
		data []byte
		want string
	}{
		{"b.kicad_pcb", []byte("(kicad_pcb (version 1))"), KiCad},
		{"x.anything", []byte("\n (kicad_pcb (version 1))"), KiCad},
		{"Board.PcbDoc", append(append([]byte{}, oleMagic...), 0, 0), Altium},
		{"Board.pcbdoc", []byte("junk"), Altium},
		{"PCB_Main.json", []byte(`{"head":{"docType":"3","editorVersion":"6.5"}}`), EasyEDAStd},
		{"export.zip", zipOf(map[string]string{"PCB_x.json": `{"head":{"docType":"3"}}`}), EasyEDAStd},
		{"proj.epro", zipOf(map[string]string{"project.json": "{}"}), EasyEDAPro},
		{"renamed.zip", zipOf(map[string]string{"project.json": "{}"}), EasyEDAPro},
		{"board.brd", []byte(`<?xml version="1.0"?><eagle version="9">`), Eagle},
		{"notes.json", []byte(`{"hello":1}`), Unknown},
		{"bom.csv", []byte("Designator,Comment"), Unknown},
	}
	for _, c := range cases {
		if got := Detect(c.name, c.data); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}

func TestKiCadPassThroughAndNoCLI(t *testing.T) {
	r, err := Converter{}.Convert(context.Background(), "b.kicad_pcb", []byte("(kicad_pcb)"))
	if err != nil || r.Format != KiCad || string(r.PCB) != "(kicad_pcb)" {
		t.Fatal(r, err)
	}
	if _, err := (Converter{}).Convert(context.Background(), "b.PcbDoc", oleMagic); !errors.Is(err, ErrUnavailable) {
		t.Fatal("want ErrUnavailable, got", err)
	}
	if _, err := (Converter{CLI: "x"}).Convert(context.Background(), "a.txt", []byte("x")); !errors.Is(err, ErrUnsupported) {
		t.Fatal("want ErrUnsupported, got", err)
	}
}

// fakeCLI writes a shell script that behaves like `kicad-cli pcb import`.
func fakeCLI(t *testing.T, body string) string {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake")
	}
	p := filepath.Join(t.TempDir(), "kicad-cli")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestConvertSuccessWithReport(t *testing.T) {
	// args: pcb import -o OUT --report-format json --report-file REP [--format F] IN
	cli := fakeCLI(t, `out="$4"; rep="$8"
case "$*" in *"--format altium"*) ;; *) echo "missing format hint" >&2; exit 1;; esac
echo '(kicad_pcb (version 20260206))' > "$out"
echo '{"messages":[{"severity":"warning","message":"Polygon pour on Top Layer approximated"}]}' > "$rep"
echo "Importing 'board.PcbDoc' using Altium Designer format..."`)
	r, err := Converter{CLI: cli}.Convert(context.Background(), "x.PcbDoc", oleMagic)
	if err != nil {
		t.Fatal(err)
	}
	if r.Format != Altium || !bytes.HasPrefix(r.PCB, []byte("(kicad_pcb")) || len(r.Messages) != 1 || !strings.Contains(r.Messages[0], "Polygon pour") {
		t.Fatalf("%+v", r)
	}
}

// kicad-cli exits 0 on failure; the converter must notice there is no board.
func TestConvertFailureExitZero(t *testing.T) {
	cli := fakeCLI(t, `echo "Importing 'board.epro' using EasyEDA / JLCEDA Pro format..."
echo "08:30:54 PM: Error: Unhandled exception class: x  what: key 'pcbs' not found"
exit 0`)
	_, err := Converter{CLI: cli}.Convert(context.Background(), "p.epro", zipOf(map[string]string{"project.json": "{}"}))
	if err == nil || !strings.Contains(err.Error(), "EasyEDA Pro import failed") || !strings.Contains(err.Error(), "pcbs") || strings.Contains(err.Error(), "PM:") {
		t.Fatal(err)
	}
}

// With a real kicad-cli (if installed), a corrupt Altium file must fail cleanly.
func TestRealCLICorruptFile(t *testing.T) {
	cli := os.Getenv("KICAD_CLI")
	if cli == "" {
		if p, err := exec.LookPath("kicad-cli"); err == nil {
			cli = p
		} else if _, err := os.Stat("/Applications/KiCad/KiCad.app/Contents/MacOS/kicad-cli"); err == nil {
			cli = "/Applications/KiCad/KiCad.app/Contents/MacOS/kicad-cli"
		}
	}
	if cli == "" {
		t.Skip("kicad-cli not installed")
	}
	_, err := Converter{CLI: cli}.Convert(context.Background(), "bad.PcbDoc", []byte("not an altium file"))
	if err == nil || !strings.Contains(err.Error(), "Altium Designer import failed") {
		t.Fatal(err)
	}
	t.Log(err)
}
