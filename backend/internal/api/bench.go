package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"

	"boardcheck/internal/bench"
	"boardcheck/internal/store"
)

// benchOut is a bring-up result from a real board, with its steps as JSON.
type benchOut struct {
	store.ListBenchRunsRow
	Steps json.RawMessage `json:"steps"`
	Log   *string         `json:"log,omitempty"`
}

// createBench stores a result uploaded by `probatio bench -server … -revision …`.
func (s *Server) createBench(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeErr(w, 400, "bad id")
		return
	}
	var in bench.Result
	// The log is up to 256 KiB of raw serial bytes, which JSON escaping can grow several times.
	dec := json.NewDecoder(io.LimitReader(r.Body, 4<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		writeErr(w, 400, "invalid JSON: "+err.Error())
		return
	}
	if err := in.Validate(); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if in.StartedAt.IsZero() || in.FinishedAt.Before(in.StartedAt) {
		writeErr(w, 400, "startedAt and finishedAt are required, finishedAt not before startedAt")
		return
	}
	if _, err := s.q.GetRevision(r.Context(), id); err != nil {
		s.dbErr(w, err)
		return
	}
	if in.Steps == nil {
		in.Steps = []bench.Step{}
	}
	steps, _ := json.Marshal(in.Steps)
	bid, err := s.q.CreateBenchRun(r.Context(), store.CreateBenchRunParams{
		RevisionID: id,
		Verdict:    in.Verdict,
		Port:       in.Port,
		Firmware:   in.Firmware,
		Steps:      string(steps),
		Log:        strings.ToValidUTF8(in.Log, string(utf8.RuneError)),
		StartedAt:  in.StartedAt.UTC(),
		FinishedAt: in.FinishedAt.UTC(),
	})
	if err != nil {
		s.dbErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]int64{"id": bid})
}

func (s *Server) listBench(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeErr(w, 400, "bad id")
		return
	}
	rows, err := s.q.ListBenchRuns(r.Context(), id)
	if err != nil {
		s.dbErr(w, err)
		return
	}
	out := make([]benchOut, 0, len(rows))
	for _, b := range rows {
		out = append(out, benchOut{ListBenchRunsRow: b, Steps: rawJSON(b.Steps, "[]")})
	}
	writeJSON(w, 200, out)
}

func (s *Server) getBench(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeErr(w, 400, "bad id")
		return
	}
	b, err := s.q.GetBenchRun(r.Context(), id)
	if err != nil {
		s.dbErr(w, err)
		return
	}
	row := store.ListBenchRunsRow{ID: b.ID, RevisionID: b.RevisionID, Verdict: b.Verdict, Port: b.Port, Firmware: b.Firmware,
		Steps: b.Steps, StartedAt: b.StartedAt, FinishedAt: b.FinishedAt, CreatedAt: b.CreatedAt}
	writeJSON(w, 200, benchOut{ListBenchRunsRow: row, Steps: rawJSON(b.Steps, "[]"), Log: &b.Log})
}
