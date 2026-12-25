package api

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"CommitIssues/internal/engine"
	"CommitIssues/internal/git"
	"CommitIssues/internal/runstate"
)

// Start analyzes root in the background so the server can answer immediately.
func (s *Server) Start(ctx context.Context, root string) {
	s.events.update(func(p *Progress) { p.State = stateScanning })
	go func() {
		if err := s.Analyze(ctx, root); err != nil && ctx.Err() == nil {
			fmt.Fprintln(os.Stderr, "Warning:", err)
		}
	}()
}

// awaitFirstAnalysis lets clients that expect finished data, such as the VS Code extension, ask early.
func (s *Server) awaitFirstAnalysis(ctx context.Context) {
	sub := s.events.subscribe()
	defer s.events.unsubscribe(sub)
	for {
		if state := s.events.current().State; state != stateScanning && state != stateAnalyzing {
			return
		}
		select {
		case <-sub:
		case <-ctx.Done():
			return
		case <-s.events.closed:
			return
		}
	}
}

// Analyze scans root and loads every conflict, publishing progress as it goes.
func (s *Server) Analyze(ctx context.Context, root string) error {
	start := time.Now()
	s.events.update(func(p *Progress) {
		*p = Progress{State: stateScanning, Revision: s.run.Revision()}
	})
	err := s.analyze(ctx, root, start)
	s.events.update(func(p *Progress) {
		p.State, p.Millis, p.Revision = stateReady, time.Since(start).Milliseconds(), s.run.Revision()
		if err != nil {
			p.State, p.Message = stateFailed, err.Error()
		}
	})
	return err
}

func (s *Server) analyze(ctx context.Context, root string, start time.Time) error {
	conflicts, roots, err := engine.FindConflicts(ctx, root)
	if err != nil {
		return err
	}
	if len(roots) > 0 {
		repo := roots[0]
		for _, candidate := range roots {
			if len(conflicts[candidate]) > 0 {
				repo = candidate
				break
			}
		}
		s.run.SetRepositoryMetadata(runstate.RepositoryMetadata{
			Name: filepath.Base(repo), Path: repo,
			CurrentBranch: git.CurrentBranch(repo), IncomingBranch: git.IncomingBranch(repo),
		})
	}
	total := 0
	current := make(map[string]bool)
	for repo, files := range conflicts {
		total += len(files)
		for _, file := range files {
			current[runstate.FileKey(repo, file)] = true
		}
	}
	for _, old := range s.run.AllAnalyses() {
		if !current[runstate.FileKey(old.Repository, old.File)] {
			s.run.RemoveAnalysis(old.Repository, old.File)
		}
	}
	s.doneMu.Lock()
	for key := range s.done {
		if repo, _, _ := strings.Cut(key, "|"); current[key] || !git.MergeInProgress(ctx, repo) {
			delete(s.done, key)
		}
	}
	s.doneMu.Unlock()
	s.events.update(func(p *Progress) { p.State, p.Total = stateAnalyzing, total })

	cfg := s.engine
	var (
		done   atomic.Int64
		failed []string
	)
	cfg.OnFile = func(engine.FileOutcome) {
		n := int(done.Add(1))
		s.events.update(func(p *Progress) {
			p.Done, p.Millis, p.Revision = max(p.Done, n), time.Since(start).Milliseconds(), s.run.Revision()
		})
	}
	for _, repo := range roots {
		if len(conflicts[repo]) == 0 {
			continue
		}
		started := time.Now().UTC()
		result, err := engine.ProcessRepository(ctx, s.run, repo, conflicts[repo], cfg, false)
		s.recordRun(repo, started, result)
		if err != nil {
			return err
		}
		for _, outcome := range result.Failed {
			failed = append(failed, outcome.File)
		}
	}
	if len(failed) > 0 {
		s.events.update(func(p *Progress) { p.Message = "Could not read " + strings.Join(failed, ", ") })
	}
	if cfg.ASTCache != nil {
		s.run.SetCacheStats(cfg.ASTCache.Stats())
	}
	return nil
}

func (s *Server) recordRun(repo string, started time.Time, result *engine.RunResult) {
	if result == nil {
		return
	}
	entry := runstate.RunHistory{
		RunID: s.run.ID, Repository: repo, StartedAt: started, CompletedAt: time.Now().UTC(),
		FilesAnalyzed: len(result.Succeeded), FailedFiles: len(result.Failed),
	}
	for _, analysis := range s.run.AnalysesFor(repo) {
		entry.CollisionCount += len(analysis.SmartDiff.Collisions)
	}
	for _, failed := range result.Failed {
		entry.ErrorSummaries = append(entry.ErrorSummaries, failed.Err.Error())
	}
	s.history.Record(entry)
}

// reload re-analyzes one file after it changed on disk.
func (s *Server) reload(ctx context.Context, repo, file string) error {
	outcome := engine.ProcessConflictFile(ctx, s.run, repo, file, s.engine, false)
	s.changed()
	return outcome.Err
}
