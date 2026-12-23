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
	"path/filepath"
	"testing"
	"time"

	"boardcheck/internal/db"
	"boardcheck/internal/worker"
)

const board = `(kicad_pcb (version 20240108) (generator "test")
 (general (thickness 1.6))
 (layers (0 "F.Cu" signal) (31 "B.Cu" signal) (44 "Edge.Cuts" user))
 (net 0 "") (net 1 "+5V") (net 2 "GND")
 (gr_rect (start 0 0) (end 40 20) (layer "Edge.Cuts"))
 (footprint "Connector:PWR" (layer "F.Cu") (at 5 10)
  (property "Reference" "J1") (property "Value" "PWR_IN 5V")
  (pad "1" smd rect (at 0 -2) (size 1 1) (layers "F.Cu") (net 1 "+5V"))
  (pad "2" smd rect (at 0 2) (size 1 1) (layers "F.Cu") (net 2 "GND")))
 (footprint "Package_SO:SOIC-8" (layer "F.Cu") (at 15 10)
  (property "Reference" "U1") (property "Value" "MCU")
  (pad "1" smd rect (at 0 -2) (size 1 1) (layers "F.Cu") (net 1 "+5V"))
  (pad "2" smd rect (at 0 2) (size 1 1) (layers "F.Cu") (net 2 "GND")))
 (segment (start 5 8) (end 15 8) (width 0.5) (layer "F.Cu") (net 1))
 (segment (start 5 12) (end 15 12) (width 0.5) (layer "F.Cu") (net 2))
)`

// End-to-end over HTTP on a real SQLite file: create project, upload, worker runs,
// read report/findings, re-run with a scenario, compare, delete.
func TestAPIOnSQLite(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	conn, err := db.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := db.Migrate(ctx, conn); err != nil {
		t.Fatal(err)
	}
	if again, err := db.Migrate(ctx, conn); err != nil || len(again) != 0 {
		t.Fatalf("migrate not idempotent: %v %v", again, err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	wk := worker.New(conn, log)
	wk.Start(ctx)
	srv := httptest.NewServer(New(conn, log, wk.Wake, nil, nil).Handler())
	defer srv.Close()

	call := func(method, path string, body io.Reader, ctype string, want int, out any) {
		t.Helper()
		req, _ := http.NewRequest(method, srv.URL+path, body)
		if ctype != "" {
			req.Header.Set("Content-Type", ctype)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, b)
		}
		if out != nil {
			if err := json.Unmarshal(b, out); err != nil {
				t.Fatalf("%s %s: %v\n%s", method, path, err, b)
			}
		}
	}

	var proj struct{ ID int64 }
	call("POST", "/api/projects", bytes.NewBufferString(`{"name":"t","description":""}`), "application/json", 201, &proj)

	var form bytes.Buffer
	mw := multipart.NewWriter(&form)
	_ = mw.WriteField("label", "rev A")
	fw, _ := mw.CreateFormFile("pcb", "t.kicad_pcb")
	_, _ = fw.Write([]byte(board))
	fw, _ = mw.CreateFormFile("bom", "bom.csv")
	_, _ = fw.Write([]byte("Refs,Value\nJ1,PWR_IN 5V\nU1,MCU\n"))
	mw.Close()
	var up struct {
		Revision struct{ ID int64 }
		RunID    int64
	}
	call("POST", "/api/projects/"+itoa(proj.ID)+"/revisions", &form, mw.FormDataContentType(), 201, &up)

	type runResp struct {
		Status   string
		Verdict  *string
		Report   *struct{ Findings []map[string]any }
		Scenario map[string]any
	}
	wait := func(id int64) runResp {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			var r runResp
			call("GET", "/api/runs/"+itoa(id), nil, "", 200, &r)
			if r.Status == "done" || r.Status == "failed" {
				return r
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("run did not finish")
		return runResp{}
	}
	r1 := wait(up.RunID)
	if r1.Status != "done" || r1.Report == nil || r1.Verdict == nil {
		t.Fatalf("run 1: %+v", r1)
	}

	var list []map[string]any
	call("GET", "/api/projects", nil, "", 200, &list)
	if len(list) != 1 || list[0]["lastVerdict"] == nil || list[0]["revisionCount"].(float64) != 1 {
		t.Fatalf("projects: %+v", list)
	}
	var revs []map[string]any
	call("GET", "/api/projects/"+itoa(proj.ID)+"/revisions", nil, "", 200, &revs)
	if len(revs) != 1 || revs[0]["lastStatus"] != "done" {
		t.Fatalf("revisions: %+v", revs)
	}

	var run2 struct{ ID int64 }
	call("POST", "/api/revisions/"+itoa(up.Revision.ID)+"/runs", bytes.NewBufferString(`{"ambientC":60,"loads":[{"ref":"U1","net":"+5V","returnNet":"GND","currentA":3}]}`), "application/json", 201, &run2)
	r2 := wait(run2.ID)
	if r2.Status != "done" {
		t.Fatalf("run 2: %+v", r2)
	}
	var fs []map[string]any
	call("GET", "/api/runs/"+itoa(run2.ID)+"/findings", nil, "", 200, &fs)
	if len(fs) == 0 {
		t.Fatal("3 A in a 0.5 mm trace must produce findings")
	}
	if _, ok := fs[0]["args"].(map[string]any); !ok {
		t.Fatalf("args should be a JSON object: %#v", fs[0]["args"])
	}
	if _, ok := fs[0]["refs"].([]any); !ok {
		t.Fatalf("refs should be a JSON array: %#v", fs[0]["refs"])
	}
	var cmp map[string][]map[string]any
	call("GET", "/api/runs/"+itoa(up.RunID)+"/compare/"+itoa(run2.ID), nil, "", 200, &cmp)
	if len(cmp["introduced"]) == 0 {
		t.Fatalf("compare: %+v", cmp)
	}
	var runs []map[string]any
	call("GET", "/api/revisions/"+itoa(up.Revision.ID)+"/runs", nil, "", 200, &runs)
	if len(runs) != 2 {
		t.Fatalf("runs: %d", len(runs))
	}
	var ms map[string]any
	call("GET", "/api/revisions/"+itoa(up.Revision.ID)+"/model", nil, "", 200, &ms)
	if ms["status"] != "unavailable" {
		t.Fatalf("model status without kicad-cli: %+v", ms)
	}

	// Bring-up result from a real board, as `probatio bench -server … -revision …` uploads it.
	rev := itoa(up.Revision.ID)
	benchBody := `{"port":"/dev/cu.usbserial-0001","startedAt":"2026-12-21T10:00:00Z","finishedAt":"2026-12-21T10:03:00Z",
		"verdict":"FAIL","steps":[{"name":"pins","result":"FAIL","code":"input_only","detail":"PWM on GPIO35"}],
		"log":"BRINGUP verdict=FAIL\n` + "\xff" + `"}`
	var bres struct{ ID int64 }
	call("POST", "/api/revisions/"+rev+"/bench", bytes.NewBufferString(benchBody), "application/json", 201, &bres)
	call("POST", "/api/revisions/"+rev+"/bench", bytes.NewBufferString(`{"verdict":"GREAT","startedAt":"2026-12-21T10:00:00Z","finishedAt":"2026-12-21T10:00:00Z"}`), "application/json", 400, nil)
	call("POST", "/api/revisions/999999/bench", bytes.NewBufferString(benchBody), "application/json", 404, nil)
	var benches []map[string]any
	call("GET", "/api/revisions/"+rev+"/bench", nil, "", 200, &benches)
	if len(benches) != 1 || benches[0]["verdict"] != "FAIL" || benches[0]["log"] != nil {
		t.Fatalf("bench list: %+v", benches)
	}
	if steps, ok := benches[0]["steps"].([]any); !ok || len(steps) != 1 {
		t.Fatalf("steps should be a JSON array: %#v", benches[0]["steps"])
	}
	var one map[string]any
	call("GET", "/api/bench/"+itoa(bres.ID), nil, "", 200, &one)
	if log, _ := one["log"].(string); log != "BRINGUP verdict=FAIL\n\uFFFD" {
		t.Fatalf("bench log: %q", one["log"])
	}

	call("DELETE", "/api/projects/"+itoa(proj.ID), nil, "", 204, nil)
	call("GET", "/api/runs/"+itoa(up.RunID), nil, "", 404, nil) // cascaded
	call("GET", "/api/bench/"+itoa(bres.ID), nil, "", 404, nil)
}

func itoa(i int64) string { return jsonNum(i) }

func jsonNum(i int64) string { b, _ := json.Marshal(i); return string(b) }
