// Package worker executes queued runs from the database.
package worker

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"runtime/debug"
	"time"

	"boardcheck/internal/analysis"
	"boardcheck/internal/fwsim"
	"boardcheck/internal/gerber"
	"boardcheck/internal/importer"
	"boardcheck/internal/store"
)

// Worker polls the run queue. Wake() makes it look immediately.
type Worker struct {
	pool    *sql.DB
	q       *store.Queries
	log     *slog.Logger
	wake    chan struct{}
	Workers int
	Sim     fwsim.Config // runs uploaded firmware; zero value: file checks only
}

func New(pool *sql.DB, log *slog.Logger) *Worker {
	return &Worker{pool: pool, q: store.New(pool), log: log, wake: make(chan struct{}, 1), Workers: 2}
}

// Wake signals that a run was queued.
func (w *Worker) Wake() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// Start launches the worker goroutines; they stop when ctx is cancelled.
func (w *Worker) Start(ctx context.Context) {
	if n, err := w.q.RequeueStaleRuns(ctx, 600); err == nil && n > 0 {
		w.log.Info("requeued stale runs", "count", n)
	}
	for i := 0; i < w.Workers; i++ {
		go w.loop(ctx)
	}
	go func() { // periodic stale sweep
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if n, err := w.q.RequeueStaleRuns(ctx, 600); err == nil && n > 0 {
					w.log.Warn("requeued stale runs", "count", n)
					w.Wake()
				}
			}
		}
	}()
}

func (w *Worker) loop(ctx context.Context) {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		for w.processOne(ctx) {
		}
		select {
		case <-ctx.Done():
			return
		case <-w.wake:
		case <-t.C:
		}
	}
}

// processOne claims and runs one job; returns true if a job was processed.
func (w *Worker) processOne(ctx context.Context) bool {
	run, err := w.q.ClaimRun(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return false
	}
	if err != nil {
		if ctx.Err() == nil {
			w.log.Error("claim run", "err", err)
		}
		return false
	}
	log := w.log.With("run", run.ID, "revision", run.RevisionID)
	log.Info("run started")
	rep, err := w.execute(ctx, run)
	if err != nil {
		log.Warn("run failed", "err", err)
		msg := err.Error()
		if ferr := w.q.FailRun(context.Background(), store.FailRunParams{ID: run.ID, ErrorMessage: &msg}); ferr != nil {
			log.Error("mark failed", "err", ferr)
		}
		return true
	}
	if err := w.save(ctx, run.ID, rep); err != nil {
		log.Error("save report", "err", err)
		msg := "saving report: " + err.Error()
		_ = w.q.FailRun(context.Background(), store.FailRunParams{ID: run.ID, ErrorMessage: &msg})
		return true
	}
	log.Info("run done", "verdict", rep.Score.Verdict, "ms", rep.DurationMS)
	return true
}

func (w *Worker) execute(ctx context.Context, run store.Run) (rep *analysis.Report, err error) {
	defer func() {
		if r := recover(); r != nil {
			w.log.Error("analysis panic", "panic", r, "stack", string(debug.Stack()))
			err = fmt.Errorf("internal error while analysing the board: %v", r)
		}
	}()
	files, err := w.q.GetRevisionFileData(ctx, run.RevisionID)
	if err != nil {
		return nil, err
	}
	in := analysis.Input{}
	var fw *store.GetRevisionFileDataRow
	for i, f := range files {
		switch f.Kind {
		case "pcb":
			in.PCB = f.Data
		case "bom":
			in.BOM = f.Data
		case "gerber":
			in.Gerbers = append(in.Gerbers, gerber.File{Name: f.Name, Data: f.Data})
		case "firmware":
			fw = &files[i]
		}
	}
	if fw != nil {
		if in.Firmware, err = w.Sim.Run(ctx, fw.Name, fw.Data, analysis.STM32Part(in.PCB)); err != nil {
			return nil, fmt.Errorf("firmware: %w", err)
		}
	}
	if rev, err := w.q.GetRevision(ctx, run.RevisionID); err == nil && rev.SourceFormat != "" && rev.SourceFormat != importer.KiCad {
		info := &analysis.ImportInfo{Format: rev.SourceFormat, Label: importer.Label(rev.SourceFormat)}
		_ = json.Unmarshal([]byte(rev.ImportMessages), &info.Messages)
		in.Source = info
	}
	if run.Scenario != "" {
		if err := json.Unmarshal([]byte(run.Scenario), &in.Scenario); err != nil {
			return nil, fmt.Errorf("scenario: %w", err)
		}
	}
	return analysis.Run(in)
}

func (w *Worker) save(ctx context.Context, runID int64, rep *analysis.Report) error {
	body, err := json.Marshal(rep)
	if err != nil {
		return err
	}
	tx, err := w.pool.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	q := w.q.WithTx(tx)
	if err := q.DeleteFindings(ctx, runID); err != nil {
		return err
	}
	for _, f := range rep.Findings {
		args, _ := json.Marshal(f.Args)
		if f.Args == nil {
			args = []byte("{}")
		}
		refs, _ := json.Marshal(f.Refs)
		if f.Refs == nil {
			refs = []byte("[]")
		}
		p := store.InsertFindingParams{RunID: runID, Key: f.ID, Category: f.Category, Severity: f.Severity, Title: f.Title, Detail: f.Detail, Fix: f.Fix, Refs: string(refs), X: f.X, Y: f.Y, Layer: f.Layer, Code: f.Code, Args: string(args)}
		if f.Value != 0 {
			v := f.Value
			p.Value = &v
		}
		if f.Limit != 0 {
			v := f.Limit
			p.LimitValue = &v
		}
		if err := q.InsertFinding(ctx, p); err != nil {
			return err
		}
	}
	verdict := rep.Score.Verdict
	score := int64(rep.Score.Score)
	report := string(body)
	var maxT, drop *float64
	if rep.Thermal != nil {
		v := rep.Thermal.MaxC
		maxT = &v
	}
	if rep.Power != nil && len(rep.Power.Loads) > 0 {
		d := math.Inf(-1)
		for _, l := range rep.Power.Loads {
			if l.Connected {
				d = math.Max(d, l.DropPct)
			}
		}
		if !math.IsInf(d, -1) {
			drop = &d
		}
	}
	if err := q.CompleteRun(ctx, store.CompleteRunParams{ID: runID, Report: &report, Verdict: &verdict, Score: &score, Errors: int64(rep.Score.Errors), Warnings: int64(rep.Score.Warnings), MaxTempC: maxT, WorstDropPct: drop}); err != nil {
		return err
	}
	return tx.Commit()
}
