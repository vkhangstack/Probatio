// Package api is the REST API used by the React UI.
package api

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"boardcheck/internal/analysis"
	"boardcheck/internal/fwsim"
	"boardcheck/internal/gerber"
	"boardcheck/internal/importer"
	"boardcheck/internal/kicad"
	"boardcheck/internal/model3d"
	"boardcheck/internal/store"
)

// Limits on uploads.
const (
	maxUpload   = 64 << 20
	maxFileSize = 32 << 20
)

// Server wires handlers to storage.
type Server struct {
	models *model3d.Service
	conv   importer.Converter
	pool   *sql.DB
	q      *store.Queries
	log    *slog.Logger
	wake   func()
	fwSim  bool
	static http.Handler
}

func New(pool *sql.DB, log *slog.Logger, wake func(), static http.Handler, models *model3d.Service) *Server {
	return &Server{pool: pool, q: store.New(pool), log: log, wake: wake, static: static, models: models}
}

// WithImporter enables Altium / EasyEDA board import through kicad-cli.
func (s *Server) WithImporter(c importer.Converter) *Server {
	s.conv = c
	return s
}

// WithFirmwareSim tells clients whether uploaded firmware is executed or only checked.
func (s *Server) WithFirmwareSim(on bool) *Server {
	s.fwSim = on
	return s
}

// Handler returns the router.
func (s *Server) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /api/health", s.health)
	m.HandleFunc("GET /api/fab-profiles", s.fabProfiles)
	m.HandleFunc("GET /api/capabilities", s.capabilities)

	m.HandleFunc("GET /api/projects", s.listProjects)
	m.HandleFunc("POST /api/projects", s.createProject)
	m.HandleFunc("GET /api/projects/{id}", s.getProject)
	m.HandleFunc("PUT /api/projects/{id}", s.updateProject)
	m.HandleFunc("DELETE /api/projects/{id}", s.deleteProject)

	m.HandleFunc("GET /api/projects/{id}/revisions", s.listRevisions)
	m.HandleFunc("POST /api/projects/{id}/revisions", s.createRevision)
	m.HandleFunc("GET /api/revisions/{id}", s.getRevision)
	m.HandleFunc("DELETE /api/revisions/{id}", s.deleteRevision)
	m.HandleFunc("GET /api/revisions/{id}/files/{fid}", s.downloadFile)
	m.HandleFunc("GET /api/revisions/{id}/scenario", s.suggestScenario)
	m.HandleFunc("GET /api/revisions/{id}/model", s.modelStatus)
	m.HandleFunc("POST /api/revisions/{id}/model", s.rebuildModel)
	m.HandleFunc("GET /api/revisions/{id}/model.glb", s.modelGLB)

	m.HandleFunc("GET /api/revisions/{id}/runs", s.listRuns)
	m.HandleFunc("POST /api/revisions/{id}/runs", s.createRun)
	m.HandleFunc("GET /api/runs/{id}", s.getRun)
	m.HandleFunc("GET /api/runs/{id}/findings", s.listFindings)
	m.HandleFunc("GET /api/runs/{id}/compare/{other}", s.compareRuns)

	m.HandleFunc("GET /api/revisions/{id}/bench", s.listBench)
	m.HandleFunc("POST /api/revisions/{id}/bench", s.createBench)
	m.HandleFunc("GET /api/bench/{id}", s.getBench)

	if s.static != nil {
		m.Handle("/", s.static)
	}
	return s.middleware(m)
}

func (s *Server) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		defer func() {
			if rec := recover(); rec != nil {
				s.log.Error("panic", "path", r.URL.Path, "panic", rec)
				writeErr(w, http.StatusInternalServerError, "internal error")
			}
		}()
		w.Header().Set("X-Content-Type-Options", "nosniff")
		sw := &statusWriter{ResponseWriter: w, status: 200}
		next.ServeHTTP(sw, r)
		if strings.HasPrefix(r.URL.Path, "/api/") {
			s.log.Info("http", "method", r.Method, "path", r.URL.Path, "status", sw.status, "ms", time.Since(start).Milliseconds())
		}
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(c int) { w.status = c; w.ResponseWriter.WriteHeader(c) }

// ---------- helpers ----------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func pathID(r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	return id, err == nil && id > 0
}

func (s *Server) dbErr(w http.ResponseWriter, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	s.log.Error("db", "err", err)
	writeErr(w, http.StatusInternalServerError, "database error")
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// ---------- handlers ----------

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if err := s.pool.PingContext(r.Context()); err != nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	writeJSON(w, 200, map[string]string{"status": "ok"})
}

func (s *Server) fabProfiles(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, analysis.FabProfiles)
}

type projectBody struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

func (b *projectBody) validate() error {
	b.Name = strings.TrimSpace(b.Name)
	if b.Name == "" || len(b.Name) > 200 {
		return errors.New("name is required (max 200 chars)")
	}
	if len(b.Description) > 4000 {
		return errors.New("description too long")
	}
	return nil
}

func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) {
	ps, err := s.q.ListProjects(r.Context())
	if err != nil {
		s.dbErr(w, err)
		return
	}
	writeJSON(w, 200, ps)
}

func (s *Server) createProject(w http.ResponseWriter, r *http.Request) {
	var b projectBody
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "invalid JSON: "+err.Error())
		return
	}
	if err := b.validate(); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	p, err := s.q.CreateProject(r.Context(), store.CreateProjectParams{Name: b.Name, Description: b.Description})
	if err != nil {
		s.dbErr(w, err)
		return
	}
	writeJSON(w, 201, p)
}

func (s *Server) getProject(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeErr(w, 400, "bad id")
		return
	}
	p, err := s.q.GetProject(r.Context(), id)
	if err != nil {
		s.dbErr(w, err)
		return
	}
	writeJSON(w, 200, p)
}

func (s *Server) updateProject(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeErr(w, 400, "bad id")
		return
	}
	var b projectBody
	if err := decode(r, &b); err != nil {
		writeErr(w, 400, "invalid JSON: "+err.Error())
		return
	}
	if err := b.validate(); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	p, err := s.q.UpdateProject(r.Context(), store.UpdateProjectParams{ID: id, Name: b.Name, Description: b.Description})
	if err != nil {
		s.dbErr(w, err)
		return
	}
	writeJSON(w, 200, p)
}

func (s *Server) deleteProject(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeErr(w, 400, "bad id")
		return
	}
	n, err := s.q.DeleteProject(r.Context(), id)
	if err != nil {
		s.dbErr(w, err)
		return
	}
	if n == 0 {
		writeErr(w, 404, "not found")
		return
	}
	w.WriteHeader(204)
}

func (s *Server) listRevisions(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeErr(w, 400, "bad id")
		return
	}
	rs, err := s.q.ListRevisions(r.Context(), id)
	if err != nil {
		s.dbErr(w, err)
		return
	}
	writeJSON(w, 200, rs)
}

type uploaded struct {
	kind, name string
	data       []byte
}

// classifyUpload decides whether a file is the PCB, the BOM or part of the fab package.
func classifyUpload(field, name string, data []byte) (string, error) {
	ext := strings.ToLower(path.Ext(name))
	switch field {
	case "pcb":
		switch importer.Detect(name, data) {
		case importer.KiCad:
			return "pcb", nil
		case importer.Unknown:
			return "", fmt.Errorf("%s: %w", name, importer.ErrUnsupported)
		}
		return "source", nil
	case "bom":
		if ext != ".csv" && ext != ".tsv" && ext != ".txt" {
			return "", fmt.Errorf("%s: BOM must be CSV/TSV (in Excel/Altium: save as CSV)", name)
		}
		return "bom", nil
	case "gerber":
		return "gerber", nil
	case "firmware":
		if _, err := fwsim.ParseImage(data); err != nil {
			return "", fmt.Errorf("%s: %w", name, err)
		}
		return "firmware", nil
	}
	return "", fmt.Errorf("unknown upload field %q", field)
}

func (s *Server) createRevision(w http.ResponseWriter, r *http.Request) {
	pid, ok := pathID(r, "id")
	if !ok {
		writeErr(w, 400, "bad id")
		return
	}
	if _, err := s.q.GetProject(r.Context(), pid); err != nil {
		s.dbErr(w, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload)
	if err := r.ParseMultipartForm(maxUpload); err != nil {
		writeErr(w, 400, "upload too large or malformed (max 64 MB)")
		return
	}
	label := strings.TrimSpace(r.FormValue("label"))
	if label == "" {
		label = "rev " + time.Now().Format("2006-01-02 15:04")
	}
	var files []uploaded
	for _, field := range []string{"pcb", "bom", "gerber", "firmware"} {
		for _, fh := range r.MultipartForm.File[field] {
			if fh.Size > maxFileSize {
				writeErr(w, 400, fh.Filename+": file too large (max 32 MB)")
				return
			}
			f, err := fh.Open()
			if err != nil {
				writeErr(w, 400, err.Error())
				return
			}
			data, err := io.ReadAll(io.LimitReader(f, maxFileSize+1))
			f.Close()
			if err != nil {
				writeErr(w, 400, err.Error())
				return
			}
			kind, err := classifyUpload(field, fh.Filename, data)
			if err != nil {
				writeErr(w, 400, err.Error())
				return
			}
			files = append(files, uploaded{kind, path.Base(fh.Filename), data})
		}
	}
	pcbCount, fabCount, fwCount := 0, 0, 0
	for _, f := range files {
		switch f.kind {
		case "pcb", "source":
			pcbCount++
		case "gerber", "bom":
			fabCount++
		case "firmware":
			fwCount++
		}
	}
	if fwCount > 1 {
		writeErr(w, 400, "upload at most one firmware file")
		return
	}
	if fwCount > 0 && pcbCount == 0 {
		writeErr(w, 400, "firmware is checked against the board: upload the PCB with it")
		return
	}
	if pcbCount > 1 {
		writeErr(w, 400, "upload at most one PCB file")
		return
	}
	if pcbCount == 0 && fabCount == 0 {
		writeErr(w, 400, "upload a PCB (.kicad_pcb, Altium .PcbDoc, EasyEDA .json/.epro), or Gerbers and/or a BOM for a fab-only check")
		return
	}
	// Boards from other EDA tools are converted to KiCad now, so every later step
	// (analysis, 3D, scenario suggestions) works on one format. The original is kept.
	sourceFormat, importMsgs := importer.KiCad, []string{}
	for i, f := range files {
		if f.kind != "source" {
			continue
		}
		res, err := s.conv.Convert(r.Context(), f.name, f.data)
		if err != nil {
			status := 422
			if errors.Is(err, importer.ErrUnavailable) {
				status = 501
			}
			writeJSON(w, status, map[string]string{"error": err.Error(), "code": importErrCode(err)})
			return
		}
		sourceFormat = res.Format
		if res.Messages != nil {
			importMsgs = res.Messages
		}
		base := strings.TrimSuffix(f.name, path.Ext(f.name))
		files = append(files, uploaded{"pcb", base + ".kicad_pcb", res.PCB})
		_ = i
	}
	// Validate before storing: the PCB must parse and zips must open.
	for _, f := range files {
		switch f.kind {
		case "pcb":
			if _, err := kicad.ParseBoard(string(f.data)); err != nil {
				writeErr(w, 400, "PCB could not be parsed: "+err.Error())
				return
			}
		case "gerber":
			if strings.EqualFold(path.Ext(f.name), ".zip") {
				if _, err := zip.NewReader(bytes.NewReader(f.data), int64(len(f.data))); err != nil {
					writeErr(w, 400, f.name+": not a valid zip")
					return
				}
			}
		}
	}
	var scenario json.RawMessage
	if sc := r.FormValue("scenario"); sc != "" {
		var tmp analysis.Scenario
		if err := json.Unmarshal([]byte(sc), &tmp); err != nil {
			writeErr(w, 400, "scenario: "+err.Error())
			return
		}
		scenario = json.RawMessage(sc)
	}

	ctx := r.Context()
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		s.dbErr(w, err)
		return
	}
	defer tx.Rollback() //nolint:errcheck
	q := s.q.WithTx(tx)
	msgsJSON, _ := json.Marshal(importMsgs)
	rev, err := q.CreateRevision(ctx, store.CreateRevisionParams{ProjectID: pid, Label: label, Notes: r.FormValue("notes"), SourceFormat: sourceFormat, ImportMessages: string(msgsJSON)})
	if err != nil {
		s.dbErr(w, err)
		return
	}
	for _, f := range files {
		sum := sha256.Sum256(f.data)
		if _, err := q.AddRevisionFile(ctx, store.AddRevisionFileParams{RevisionID: rev.ID, Kind: f.kind, Name: f.name, SizeBytes: int64(len(f.data)), Sha256: hex.EncodeToString(sum[:]), Data: f.data}); err != nil {
			s.dbErr(w, err)
			return
		}
	}
	if scenario == nil {
		scenario = json.RawMessage("{}")
	}
	run, err := q.CreateRun(ctx, store.CreateRunParams{RevisionID: rev.ID, Scenario: string(scenario)})
	if err != nil {
		s.dbErr(w, err)
		return
	}
	if err := q.TouchProject(ctx, pid); err != nil {
		s.dbErr(w, err)
		return
	}
	if err := tx.Commit(); err != nil {
		s.dbErr(w, err)
		return
	}
	s.wake()
	if s.models != nil && pcbCount > 0 {
		s.models.EnsureAsync(rev.ID, false)
	}
	writeJSON(w, 201, map[string]any{"revision": rev, "runId": run.ID, "sourceFormat": sourceFormat, "importMessages": importMsgs})
}

func (s *Server) getRevision(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeErr(w, 400, "bad id")
		return
	}
	rev, err := s.q.GetRevision(r.Context(), id)
	if err != nil {
		s.dbErr(w, err)
		return
	}
	files, err := s.q.ListRevisionFiles(r.Context(), id)
	if err != nil {
		s.dbErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"revision": rev, "files": files})
}

func (s *Server) deleteRevision(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeErr(w, 400, "bad id")
		return
	}
	n, err := s.q.DeleteRevision(r.Context(), id)
	if err != nil {
		s.dbErr(w, err)
		return
	}
	if n == 0 {
		writeErr(w, 404, "not found")
		return
	}
	w.WriteHeader(204)
}

func (s *Server) downloadFile(w http.ResponseWriter, r *http.Request) {
	id, ok1 := pathID(r, "id")
	fid, ok2 := pathID(r, "fid")
	if !ok1 || !ok2 {
		writeErr(w, 400, "bad id")
		return
	}
	f, err := s.q.GetRevisionFile(r.Context(), store.GetRevisionFileParams{ID: fid, RevisionID: id})
	if err != nil {
		s.dbErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", f.Name))
	_, _ = w.Write(f.Data)
}

// suggestScenario returns the auto-completed operating point for a revision so
// the UI can pre-fill the scenario editor.
func (s *Server) suggestScenario(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeErr(w, 400, "bad id")
		return
	}
	files, err := s.q.GetRevisionFileData(r.Context(), id)
	if err != nil {
		s.dbErr(w, err)
		return
	}
	for _, f := range files {
		if f.Kind != "pcb" {
			continue
		}
		b, err := kicad.ParseBoard(string(f.Data))
		if err != nil {
			writeErr(w, 422, err.Error())
			return
		}
		b.ResolvePadLayers()
		sc := analysis.AutoComplete(analysis.Scenario{}, b)
		analysis.EmptySlices(&sc)
		nets, refs := append([]string{}, b.Nets...), []map[string]string{}
		for _, fp := range b.Footprints {
			refs = append(refs, map[string]string{"ref": fp.Ref, "value": fp.Value})
		}
		writeJSON(w, 200, map[string]any{"scenario": sc, "nets": nets, "parts": refs})
		return
	}
	writeErr(w, 404, "revision has no PCB")
}

func (s *Server) listRuns(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeErr(w, 400, "bad id")
		return
	}
	rs, err := s.q.ListRunsByRevision(r.Context(), id)
	if err != nil {
		s.dbErr(w, err)
		return
	}
	writeJSON(w, 200, rs)
}

func (s *Server) createRun(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeErr(w, 400, "bad id")
		return
	}
	if _, err := s.q.GetRevision(r.Context(), id); err != nil {
		s.dbErr(w, err)
		return
	}
	var sc analysis.Scenario
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if len(bytes.TrimSpace(body)) == 0 {
		body = []byte("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&sc); err != nil {
		writeErr(w, 400, "scenario: "+err.Error())
		return
	}
	if err := validateScenario(sc); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	// strip previously-inferred entries; they will be re-inferred
	clean, _ := json.Marshal(stripAssumed(sc))
	run, err := s.q.CreateRun(r.Context(), store.CreateRunParams{RevisionID: id, Scenario: string(clean)})
	if err != nil {
		s.dbErr(w, err)
		return
	}
	s.wake()
	writeJSON(w, 201, run)
}

func validateScenario(sc analysis.Scenario) error {
	if sc.AmbientC < -55 || sc.AmbientC > 150 {
		return errors.New("ambientC must be between -55 and 150")
	}
	if sc.AirflowMS < 0 || sc.AirflowMS > 20 {
		return errors.New("airflowMs must be between 0 and 20")
	}
	if sc.FabProfile != "" {
		if _, ok := analysis.FabProfiles[sc.FabProfile]; !ok {
			return fmt.Errorf("unknown fabProfile %q", sc.FabProfile)
		}
	}
	for _, rl := range sc.Rails {
		if rl.Net == "" {
			return errors.New("every rail needs a net")
		}
		if rl.Voltage < 0 || rl.Voltage > 1000 {
			return fmt.Errorf("rail %s: voltage out of range", rl.Net)
		}
	}
	for _, l := range sc.Loads {
		if l.Ref == "" || l.CurrentA < 0 || l.CurrentA > 500 {
			return fmt.Errorf("load %q: ref required and current must be 0..500 A", l.Ref)
		}
	}
	if len(sc.Loads) > 2000 || len(sc.Rails) > 200 {
		return errors.New("scenario too large")
	}
	return nil
}

func stripAssumed(sc analysis.Scenario) analysis.Scenario {
	var rails []analysis.Rail
	for _, r := range sc.Rails {
		if !r.Assumed {
			rails = append(rails, r)
		}
	}
	var loads []analysis.Load
	for _, l := range sc.Loads {
		if !l.Assumed {
			loads = append(loads, l)
		}
	}
	sc.Rails, sc.Loads, sc.Assumed = rails, loads, nil
	return sc
}

func (s *Server) getRun(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeErr(w, 400, "bad id")
		return
	}
	run, err := s.q.GetRun(r.Context(), id)
	if err != nil {
		s.dbErr(w, err)
		return
	}
	// Send the report as raw JSON rather than base64 bytes.
	out := map[string]any{
		"id": run.ID, "revisionId": run.RevisionID, "status": run.Status, "verdict": run.Verdict, "score": run.Score,
		"errors": run.Errors, "warnings": run.Warnings, "maxTempC": run.MaxTempC, "worstDropPct": run.WorstDropPct,
		"errorMessage": run.ErrorMessage, "createdAt": run.CreatedAt, "startedAt": run.StartedAt, "finishedAt": run.FinishedAt,
		"scenario": rawJSON(run.Scenario, "{}"), "report": rawJSONPtr(run.Report),
	}
	writeJSON(w, 200, out)
}

// rawJSON embeds a JSON text column verbatim (falling back to def when empty or invalid).
func rawJSON(s, def string) json.RawMessage {
	if s == "" || !json.Valid([]byte(s)) {
		return json.RawMessage(def)
	}
	return json.RawMessage(s)
}

func rawJSONPtr(s *string) json.RawMessage {
	if s == nil {
		return json.RawMessage("null")
	}
	return rawJSON(*s, "null")
}

// findingOut is a stored finding with its JSON columns decoded.
type findingOut struct {
	ID         int64           `json:"id"`
	RunID      int64           `json:"runId"`
	Key        string          `json:"key"`
	Code       string          `json:"code"`
	Args       json.RawMessage `json:"args"`
	Category   string          `json:"category"`
	Severity   string          `json:"severity"`
	Title      string          `json:"title"`
	Detail     string          `json:"detail"`
	Fix        string          `json:"fix"`
	Refs       json.RawMessage `json:"refs"`
	X          *float64        `json:"x"`
	Y          *float64        `json:"y"`
	Layer      string          `json:"layer"`
	Value      *float64        `json:"value"`
	LimitValue *float64        `json:"limitValue"`
}

func toFindingsOut(fs []store.Finding) []findingOut {
	out := make([]findingOut, 0, len(fs))
	for _, f := range fs {
		out = append(out, findingOut{ID: f.ID, RunID: f.RunID, Key: f.Key, Code: f.Code, Args: rawJSON(f.Args, "{}"), Category: f.Category, Severity: f.Severity,
			Title: f.Title, Detail: f.Detail, Fix: f.Fix, Refs: rawJSON(f.Refs, "[]"), X: f.X, Y: f.Y, Layer: f.Layer, Value: f.Value, LimitValue: f.LimitValue})
	}
	return out
}

func (s *Server) listFindings(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeErr(w, 400, "bad id")
		return
	}
	fs, err := s.q.ListFindings(r.Context(), id)
	if err != nil {
		s.dbErr(w, err)
		return
	}
	writeJSON(w, 200, toFindingsOut(fs))
}

// compareRuns diffs findings between two runs (e.g. rev A vs rev B) by key.
func (s *Server) compareRuns(w http.ResponseWriter, r *http.Request) {
	a, ok1 := pathID(r, "id")
	b, ok2 := pathID(r, "other")
	if !ok1 || !ok2 {
		writeErr(w, 400, "bad id")
		return
	}
	fa, err := s.q.ListFindings(r.Context(), a)
	if err != nil {
		s.dbErr(w, err)
		return
	}
	fb, err := s.q.ListFindings(r.Context(), b)
	if err != nil {
		s.dbErr(w, err)
		return
	}
	ka, kb := map[string]store.Finding{}, map[string]store.Finding{}
	for _, f := range fa {
		ka[f.Key] = f
	}
	for _, f := range fb {
		kb[f.Key] = f
	}
	resolved, introduced, persisting := []store.Finding{}, []store.Finding{}, []store.Finding{}
	for k, f := range ka {
		if _, ok := kb[k]; ok {
			persisting = append(persisting, kb[k])
		} else {
			resolved = append(resolved, f)
		}
	}
	for k, f := range kb {
		if _, ok := ka[k]; !ok {
			introduced = append(introduced, f)
		}
	}
	writeJSON(w, 200, map[string]any{"resolved": toFindingsOut(resolved), "introduced": toFindingsOut(introduced), "persisting": toFindingsOut(persisting)})
}

func importErrCode(err error) string {
	switch {
	case errors.Is(err, importer.ErrUnavailable):
		return "import.unavailable"
	case errors.Is(err, importer.ErrUnsupported):
		return "import.unsupported"
	}
	return "import.failed"
}

// capabilities tells the UI which inputs this server accepts.
func (s *Server) capabilities(w http.ResponseWriter, r *http.Request) {
	imp := s.conv.CLI != ""
	writeJSON(w, 200, map[string]any{
		"import":   imp,
		"model3d":  s.models != nil && s.models.Available(),
		"formats":  map[bool][]string{true: {"kicad", "altium", "easyeda-std", "easyeda-pro", "eagle"}, false: {"kicad"}}[imp],
		"fabOnly":  true,
		"firmware": s.fwSim,
		"kicadCLI": s.conv.Version,
	})
}

// ---------- 3D model ----------

// modelStatus reports whether the realistic 3D model is ready, building, or unavailable.
func (s *Server) modelStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeErr(w, 400, "bad id")
		return
	}
	if s.models == nil || !s.models.Available() {
		writeJSON(w, 200, map[string]any{"status": "unavailable", "reason": "kicad-cli is not installed on the server; showing the simplified 3D view"})
		return
	}
	if s.models.Pending(id) {
		writeJSON(w, 200, map[string]any{"status": "building"})
		return
	}
	if _, err := s.q.GetRevisionPCB(r.Context(), id); errors.Is(err, sql.ErrNoRows) {
		writeJSON(w, 200, map[string]any{"status": "unavailable", "reason": "no PCB in this revision (fab-only check)"})
		return
	}
	meta, err := s.q.GetBoardModelMeta(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		if _, err := s.q.GetRevision(r.Context(), id); err != nil {
			s.dbErr(w, err)
			return
		}
		s.models.EnsureAsync(id, false) // revisions uploaded before 3D support
		writeJSON(w, 200, map[string]any{"status": "building"})
		return
	}
	if err != nil {
		s.dbErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"revisionId": meta.RevisionID, "status": meta.Status, "sha256": meta.Sha256, "missing": rawJSON(meta.Missing, "[]"),
		"log": meta.Log, "tool": meta.Tool, "createdAt": meta.CreatedAt, "sizeBytes": meta.SizeBytes})
}

func (s *Server) rebuildModel(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeErr(w, 400, "bad id")
		return
	}
	if s.models == nil || !s.models.Available() {
		writeErr(w, 503, "kicad-cli is not installed on the server")
		return
	}
	if _, err := s.q.GetRevision(r.Context(), id); err != nil {
		s.dbErr(w, err)
		return
	}
	s.models.EnsureAsync(id, true)
	writeJSON(w, 202, map[string]string{"status": "building"})
}

func (s *Server) modelGLB(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeErr(w, 400, "bad id")
		return
	}
	m, err := s.q.GetBoardModelGLB(r.Context(), id)
	if err != nil {
		s.dbErr(w, err)
		return
	}
	etag := `"` + m.Sha256 + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, max-age=0, must-revalidate")
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "model/gltf-binary")
	w.Header().Set("Vary", "Accept-Encoding")
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		// KiCad GLBs are mostly uncompressed vertex data: ~7x smaller gzipped.
		w.Header().Set("Content-Encoding", "gzip")
		gz, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
		_, _ = gz.Write(m.Glb)
		_ = gz.Close()
		return
	}
	_, _ = w.Write(m.Glb)
}

// ParseGerberForPreview is exported for tests.
var _ = gerber.ParsePackage
