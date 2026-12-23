package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"boardcheck/internal/db"
	"boardcheck/internal/importer"
	"boardcheck/internal/worker"
)

type harness struct {
	t   *testing.T
	srv *httptest.Server
}

func newHarness(t *testing.T, conv importer.Converter) *harness {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	conn, err := db.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if _, err := db.Migrate(ctx, conn); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	wk := worker.New(conn, log)
	wk.Start(ctx)
	srv := httptest.NewServer(New(conn, log, wk.Wake, nil, nil).WithImporter(conv).Handler())
	t.Cleanup(srv.Close)
	return &harness{t, srv}
}

func (h *harness) upload(files map[string][2]string) (int, map[string]any) {
	h.t.Helper()
	var pid struct{ ID int64 }
	res, err := http.Post(h.srv.URL+"/api/projects", "application/json", strings.NewReader(`{"name":"p"}`))
	if err != nil {
		h.t.Fatal(err)
	}
	_ = json.NewDecoder(res.Body).Decode(&pid)
	res.Body.Close()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for field, nc := range files {
		fw, _ := mw.CreateFormFile(strings.SplitN(field, "#", 2)[0], nc[0])
		_, _ = fw.Write([]byte(nc[1]))
	}
	mw.Close()
	res, err = http.Post(h.srv.URL+"/api/projects/"+itoa(pid.ID)+"/revisions", mw.FormDataContentType(), &body)
	if err != nil {
		h.t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func (h *harness) waitReport(runID float64) map[string]any {
	h.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		res, err := http.Get(h.srv.URL + "/api/runs/" + itoa(int64(runID)))
		if err != nil {
			h.t.Fatal(err)
		}
		var r map[string]any
		_ = json.NewDecoder(res.Body).Decode(&r)
		res.Body.Close()
		switch r["status"] {
		case "done":
			return r["report"].(map[string]any)
		case "failed":
			h.t.Fatalf("run failed: %v", r["errorMessage"])
		}
	}
	h.t.Fatal("timeout")
	return nil
}

const gtl = "%TF.FileFunction,Copper,L1,Top*%\n%FSLAX46Y46*%\n%MOMM*%\n%TA.AperFunction,SMDPad,CuDef*%\n%ADD10R,1X1*%\n%TD*%\n%ADD11C,0.1*%\nD10*\nX1000000Y1000000D03*\nD11*\nX0Y0D02*\nX5000000Y0D01*\nM02*\n"
const gko = "%TF.FileFunction,Profile,NP*%\n%FSLAX46Y46*%\n%MOMM*%\n%ADD10C,0.05*%\nD10*\nX0Y0D02*\nX40000000Y0D01*\nX40000000Y20000000D01*\nX0Y20000000D01*\nX0Y0D01*\nM02*\n"

func TestFabOnlyUpload(t *testing.T) {
	h := newHarness(t, importer.Converter{})
	code, out := h.upload(map[string][2]string{
		"gerber#1": {"Board.GTL", gtl},
		"gerber#2": {"Board.GKO", gko},
		"bom":      {"bom.csv", "Designator,Comment\nR1,10k\n"},
	})
	if code != 201 {
		t.Fatal(code, out)
	}
	rep := h.waitReport(out["runId"].(float64))
	if rep["mode"] != "fab-only" || rep["power"] != nil || rep["thermal"] != nil {
		t.Fatalf("mode=%v power=%v", rep["mode"], rep["power"])
	}
	b := rep["board"].(map[string]any)
	if b["widthMm"].(float64) != 40 || b["heightMm"].(float64) != 20 {
		t.Fatalf("board from gerber: %+v", b)
	}
	var codes []string
	for _, f := range rep["findings"].([]any) {
		codes = append(codes, f.(map[string]any)["code"].(string))
	}
	// 0.1 mm trace < JLC 0.127, no top mask, BOM without MPN
	for _, want := range []string{"fab.minline", "fab.missing.top_mask", "bom.no_mpn"} {
		if !strings.Contains(strings.Join(codes, ","), want) {
			t.Errorf("missing %s in %v", want, codes)
		}
	}
}

func TestImportNeedsCLI(t *testing.T) {
	h := newHarness(t, importer.Converter{})
	code, out := h.upload(map[string][2]string{"pcb": {"Board.PcbDoc", "\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1rest"}})
	if code != 501 || out["code"] != "import.unavailable" {
		t.Fatal(code, out)
	}
	code, out = h.upload(map[string][2]string{"pcb": {"notes.txt", "hello"}})
	if code != 400 || !strings.Contains(out["error"].(string), "unsupported PCB file") {
		t.Fatal(code, out)
	}
	code, _ = h.upload(map[string][2]string{})
	if code != 400 {
		t.Fatal("empty upload must be rejected", code)
	}
}

func TestAltiumImportEndToEnd(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip()
	}
	// Fake kicad-cli that "converts" by writing our test board and a warning report.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "board.kicad_pcb"), []byte(board), 0o600); err != nil {
		t.Fatal(err)
	}
	cli := filepath.Join(dir, "kicad-cli")
	script := "#!/bin/sh\ncp " + filepath.Join(dir, "board.kicad_pcb") + " \"$4\"\n" +
		"echo '{\"items\":[{\"message\":\"Region on Mechanical 13 ignored\"}]}' > \"$8\"\n"
	if err := os.WriteFile(cli, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, importer.Converter{CLI: cli, Version: "10.0.5"})
	code, out := h.upload(map[string][2]string{
		"pcb": {"MainBoard.PcbDoc", "\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1rest"},
		"bom": {"MainBoard.csv", "Comment,Designator,Footprint\nPWR_IN 5V,J1,X\nMCU,U1,Y\n"},
	})
	if code != 201 || out["sourceFormat"] != "altium" {
		t.Fatal(code, out)
	}
	rep := h.waitReport(out["runId"].(float64))
	if rep["mode"] != "full" || rep["power"] == nil {
		t.Fatalf("imported board should get the full analysis: %v", rep["mode"])
	}
	src := rep["source"].(map[string]any)
	if src["format"] != "altium" || src["label"] != "Altium Designer" {
		t.Fatalf("source %+v", src)
	}
	codes := ""
	for _, f := range rep["findings"].([]any) {
		codes += f.(map[string]any)["code"].(string) + ","
	}
	if !strings.Contains(codes, "import.converted") || !strings.Contains(codes, "import.warnings") {
		t.Fatalf("import findings missing: %s", codes)
	}
	// the original and the converted board are both stored
	rev := out["revision"].(map[string]any)
	res, _ := http.Get(h.srv.URL + "/api/revisions/" + itoa(int64(rev["id"].(float64))))
	var rv struct{ Files []struct{ Kind, Name string } }
	_ = json.NewDecoder(res.Body).Decode(&rv)
	res.Body.Close()
	kinds := ""
	for _, f := range rv.Files {
		kinds += f.Kind + ":" + f.Name + " "
	}
	if !strings.Contains(kinds, "source:MainBoard.PcbDoc") || !strings.Contains(kinds, "pcb:MainBoard.kicad_pcb") {
		t.Fatal(kinds)
	}
}

func TestFirmwareUploadIsValidated(t *testing.T) {
	h := newHarness(t, importer.Converter{})
	for name, files := range map[string]map[string][2]string{
		"not an ESP32 or STM32 firmware image": {"pcb": {"b.kicad_pcb", "(kicad_pcb (version 1))"}, "firmware": {"a.bin", "hello"}},
		"upload the PCB":                       {"firmware": {"a.bin", minimalFirmware()}},
		"at most one":                          {"pcb": {"b.kicad_pcb", "(kicad_pcb (version 1))"}, "firmware#1": {"a.bin", minimalFirmware()}, "firmware#2": {"b.bin", minimalFirmware()}},
	} {
		code, out := h.upload(files)
		if msg, _ := out["error"].(string); code != 400 || !strings.Contains(msg, name) {
			t.Errorf("%s: %d %v", name, code, out)
		}
	}
}

func TestFirmwareUploadReachesReport(t *testing.T) {
	pcb, err := os.ReadFile("../../../examples/demo-board/probatio-demo.kicad_pcb")
	if err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, importer.Converter{})
	code, out := h.upload(map[string][2]string{"pcb": {"demo.kicad_pcb", string(pcb)}, "firmware": {"a.bin", minimalFirmware()}})
	if code != 201 {
		t.Fatal(code, out)
	}
	rep := h.waitReport(out["runId"].(float64))
	fw, _ := rep["firmware"].(map[string]any)
	if fw == nil || fw["file"] != "a.bin" || fw["simulated"] != false || !strings.Contains(fw["pinMap"].(string), "30-pin") {
		t.Fatalf("firmware: %v", fw)
	}
}

// minimalFirmware is the smallest image that passes validation: one segment, no hash.
func minimalFirmware() string {
	desc := make([]byte, 256)
	copy(desc, "\x32\x54\xcd\xab")
	d := append(make([]byte, 24), 0, 0, 0, 0, 0, 1, 0, 0)
	d[0], d[1] = 0xE9, 1
	d = append(d, desc...)
	sum := byte(0xEF)
	for _, b := range desc {
		sum ^= b
	}
	for len(d)%16 != 15 {
		d = append(d, 0)
	}
	return string(append(d, sum))
}
