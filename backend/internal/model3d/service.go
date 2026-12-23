package model3d

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"

	"boardcheck/internal/store"
)

// Service builds and caches board GLBs in the database, one export at a time
// (kicad-cli is CPU- and memory-heavy) and never twice for the same revision.
type Service struct {
	cfg      Config
	q        *store.Queries
	log      *slog.Logger
	sem      chan struct{}
	mu       sync.Mutex
	inflight map[int64]chan struct{}
}

func NewService(cfg Config, q *store.Queries, log *slog.Logger) *Service {
	return &Service{cfg: cfg, q: q, log: log, sem: make(chan struct{}, 1), inflight: map[int64]chan struct{}{}}
}

func (s *Service) Available() bool { return s.cfg.Available() }

// Pending reports whether a build for the revision is running or queued.
func (s *Service) Pending(rev int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.inflight[rev]
	return ok
}

// EnsureAsync starts a build in the background when none exists (or force).
func (s *Service) EnsureAsync(rev int64, force bool) {
	if !s.cfg.Available() {
		return
	}
	go func() {
		if err := s.Ensure(context.Background(), rev, force); err != nil {
			s.log.Warn("3d model", "revision", rev, "err", err)
		}
	}()
}

// Ensure builds the model for a revision unless it already exists.
func (s *Service) Ensure(ctx context.Context, rev int64, force bool) error {
	s.mu.Lock()
	if ch, ok := s.inflight[rev]; ok {
		s.mu.Unlock()
		select {
		case <-ch:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if !force {
		if _, err := s.q.GetBoardModelMeta(ctx, rev); err == nil {
			s.mu.Unlock()
			return nil
		} else if !errors.Is(err, sql.ErrNoRows) {
			s.mu.Unlock()
			return err
		}
	}
	done := make(chan struct{})
	s.inflight[rev] = done
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.inflight, rev)
		s.mu.Unlock()
		close(done)
	}()

	s.sem <- struct{}{}
	defer func() { <-s.sem }()

	pcb, err := s.q.GetRevisionPCB(ctx, rev)
	if err != nil {
		return err
	}
	res, err := s.cfg.Export(ctx, pcb)
	if err != nil {
		log := err.Error()
		if res != nil && res.Log != "" {
			log += "\n" + res.Log
		}
		return errors.Join(err, s.q.UpsertBoardModel(ctx, store.UpsertBoardModelParams{RevisionID: rev, Status: "failed", Missing: "[]", Log: log}))
	}
	missing, _ := json.Marshal(res.Missing)
	if res.Missing == nil {
		missing = []byte("[]")
	}
	s.log.Info("3d model built", "revision", rev, "bytes", len(res.GLB), "missing", len(res.Missing))
	return s.q.UpsertBoardModel(ctx, store.UpsertBoardModelParams{RevisionID: rev, Status: "ready", Glb: res.GLB, Sha256: res.SHA256, Missing: string(missing), Log: res.Log, Tool: res.Tool})
}
