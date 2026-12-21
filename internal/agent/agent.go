package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/nikanjam/LOG-DETECTIVE/internal/buffer"
	filecol "github.com/nikanjam/LOG-DETECTIVE/internal/collectors/file"
	"github.com/nikanjam/LOG-DETECTIVE/internal/collectors/journal"
	"github.com/nikanjam/LOG-DETECTIVE/internal/config"
	"github.com/nikanjam/LOG-DETECTIVE/internal/discovery"
	"github.com/nikanjam/LOG-DETECTIVE/internal/discovery/nginx"
	"github.com/nikanjam/LOG-DETECTIVE/internal/filewatcher"
	"github.com/nikanjam/LOG-DETECTIVE/internal/health"
	"github.com/nikanjam/LOG-DETECTIVE/internal/hostinfo"
	"github.com/nikanjam/LOG-DETECTIVE/internal/identity"
	"github.com/nikanjam/LOG-DETECTIVE/internal/paths"
	"github.com/nikanjam/LOG-DETECTIVE/internal/protocol"
	"github.com/nikanjam/LOG-DETECTIVE/internal/sender"
	"github.com/nikanjam/LOG-DETECTIVE/internal/state"
	"github.com/nikanjam/LOG-DETECTIVE/internal/version"
)

const shutdownTimeout = 15 * time.Second

type Agent struct {
	cfg     config.Config
	log     *slog.Logger
	store   *state.Store
	buf     *buffer.Buffer
	health  *health.Registry
	host    hostinfo.Info
	agentID string

	mu        sync.Mutex
	degraded  string
	sources   map[string]string
	persisted map[string]map[int64]int64
}

func Run(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	if err := os.MkdirAll(cfg.Agent.DataDir, 0o750); err != nil {
		return err
	}
	host, err := hostinfo.Collect(cfg.Agent.Hostname)
	if err != nil {
		return err
	}
	store, err := state.Open(filepath.Join(cfg.Agent.DataDir, "agent.db"))
	if err != nil {
		return err
	}
	agentID, err := identity.LoadOrCreate(cfg.Agent.DataDir, store)
	if err != nil {
		_ = store.Close()
		return err
	}
	buf, err := buffer.Open(store, buffer.Options{
		Dir:              filepath.Join(cfg.Agent.DataDir, "buffer"),
		MaxSizeBytes:     cfg.Buffer.MaxSizeBytes,
		WarnSizeBytes:    cfg.Buffer.WarnSizeBytes,
		MinFreeDiskBytes: cfg.Buffer.MinFreeDiskBytes,
		SegmentMaxBytes:  cfg.Buffer.SegmentMaxBytes,
		DeliveredGrace:   cfg.Buffer.DeliveredGrace,
	})
	if err != nil {
		_ = store.Close()
		return err
	}

	reg := health.New(agentID, version.Agent, version.Protocol, host.Hostname, host.BootID)
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	srv := &http.Server{Addr: cfg.Health.Listen, Handler: reg.Handler()}
	healthErr := make(chan error, 1)
	go func() {
		err := srv.ListenAndServe()
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			healthErr <- err
			cancel()
			return
		}
		healthErr <- nil
	}()

	snd, err := sender.New(buf, store, sender.Options{
		Endpoint: cfg.Sender.Endpoint, BatchSize: cfg.Sender.BatchSize, BatchMaxBytes: cfg.Sender.BatchMaxBytes,
		Timeout: cfg.Sender.Timeout, RetryMaxInterval: cfg.Sender.RetryMaxInterval,
		CAFile: cfg.Sender.CAFile, CertFile: cfg.Sender.CertFile, KeyFile: cfg.Sender.KeyFile,
		InsecureSkipVerify: cfg.Sender.InsecureSkipVerify, AgentID: agentID,
	})
	if err != nil {
		cancel()
		_ = srv.Close()
		_ = buf.Close()
		_ = store.Close()
		return err
	}

	a := &Agent{cfg: cfg, log: log, store: store, buf: buf, health: reg, host: host, agentID: agentID, sources: map[string]string{}, persisted: map[string]map[int64]int64{}}
	if buf.Corrupt() {
		a.markDegraded("buffer_corrupt")
		reg.SetStatus("degraded", "buffer_corrupt", true)
	} else {
		reg.SetStatus("running", "", false)
	}
	log.Info("agent started", "agent_id", agentID, "hostname", host.Hostname, "distribution", host.Distribution)

	var wg sync.WaitGroup
	errCh := make(chan error, 3)
	start := func(fn func() error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := fn(); err != nil && !errors.Is(err, context.Canceled) {
				errCh <- err
				cancel()
			}
		}()
	}
	start(func() error { return a.collectLoop(runCtx) })
	start(func() error { return a.sendLoop(runCtx, snd) })
	start(func() error { return a.syncLoop(runCtx) })

	var runErr error
	select {
	case <-ctx.Done():
		reg.SetStatus("stopping", "", false)
	case err := <-errCh:
		runErr = err
		reg.SetStatus("stopping", err.Error(), false)
	case err := <-healthErr:
		if err != nil {
			runErr = fmt.Errorf("health server: %w", err)
			reg.SetStatus("stopping", runErr.Error(), false)
		}
	}
	cancel()

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer shutdownCancel()
	select {
	case <-done:
	case <-shutdownCtx.Done():
		if runErr == nil {
			runErr = fmt.Errorf("shutdown timed out before collectors stopped")
		}
		log.Error("shutdown timed out", "err", runErr)
	}

	for shutdownCtx.Err() == nil {
		n, err := snd.SendOnce(shutdownCtx)
		if err != nil {
			log.Warn("final send failed", "err", err)
			break
		}
		if n == 0 {
			break
		}
	}
	if err := buf.Sync(); err != nil && runErr == nil {
		runErr = err
	}
	if err := srv.Shutdown(shutdownCtx); err != nil && runErr == nil {
		runErr = err
	}
	if err := buf.Close(); err != nil && runErr == nil {
		runErr = err
	}
	if err := store.Close(); err != nil && runErr == nil {
		runErr = err
	}
	if runErr != nil {
		reg.SetStatus("stopped", runErr.Error(), true)
		return runErr
	}
	reg.SetStatus("stopped", "", false)
	return nil
}

func (a *Agent) syncLoop(ctx context.Context) error {
	t := time.NewTicker(a.cfg.Buffer.FsyncInterval)
	defer t.Stop()
	failures := 0
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			if err := a.buf.Sync(); err != nil {
				failures++
				a.log.Error("buffer sync failed", "err", err)
				a.markDegraded("buffer_sync_failed")
				if failures >= 3 {
					return fmt.Errorf("buffer sync failed: %w", err)
				}
				continue
			}
			failures = 0
		}
	}
}

func (a *Agent) sendLoop(ctx context.Context, snd *sender.Sender) error {
	attempt := 0
	for {
		if ctx.Err() != nil {
			return nil
		}
		n, err := snd.SendOnce(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			a.markDegraded("send failed")
			wait := sender.Backoff(attempt, a.cfg.Sender.RetryMaxInterval)
			attempt++
			a.log.Warn("send failed", "err", err, "retry_in", wait.String())
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(wait):
			}
			continue
		}
		attempt = 0
		if n > 0 {
			a.health.AddSent(n)
			a.health.MarkSend()
			a.clearDegraded("send failed")
			continue
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(a.cfg.Sender.FlushInterval):
		}
	}
}

func (a *Agent) collectLoop(ctx context.Context) error {
	watcher, err := filewatcher.New()
	if err != nil {
		a.log.Warn("inotify unavailable; polling only", "err", err)
	} else {
		defer watcher.Close()
	}
	readers := map[string]*filecol.Manager{}
	defer func() {
		for _, r := range readers {
			_ = r.Close()
		}
	}()

	journalStatus := "unsupported"
	var journalCollector *journal.Collector
	var journalNative *journal.Native
	sourceID := protocol.SourceID("journal", "system")
	if a.cfg.Collection.JournalEnabled {
		if !journal.Available() {
			journalStatus = "unsupported"
			a.markDegraded("journal_unsupported")
		} else {
			journalNative = journal.NewNative()
			journalCollector = journal.NewCollector(journalNative, a.agentID, sourceID, a.host.Hostname, a.host.BootID)
			if cp, ok, err := a.store.Checkpoint(sourceID); err != nil {
				return err
			} else if ok {
				journalCollector.Restore(cp.JournalCursor)
			}
			gap, startErr := journalCollector.Start()
			if startErr != nil {
				a.log.Error("journal collector unavailable", "err", startErr)
				journalStatus = "error"
				a.markDegraded("journal_unavailable")
				_ = journalNative.Close()
				journalCollector = nil
				journalNative = nil
			} else {
				journalStatus = "active"
				defer journalNative.Close()
				if gap {
					journalStatus = "degraded"
					a.health.AddJournalGap()
					a.markDegraded("journal_gap")
					if err := a.persistOperational(sourceID, "journal_gap"); err != nil {
						return err
					}
				}
			}
		}
	} else {
		journalStatus = "paused_buffer_full"
		journalStatus = "unsupported"
	}

	discover := time.NewTicker(a.cfg.Collection.DiscoveryInterval)
	reconcile := time.NewTicker(a.cfg.Collection.ReconcileInterval)
	defer discover.Stop()
	defer reconcile.Stop()

	sources, err := a.discover(ctx)
	if err != nil {
		a.log.Error("initial discovery failed", "err", err)
		a.markDegraded("discovery_failed")
	}
	a.applySources(readers, sources, watcher)

	readAll := func() error {
		if watcher != nil {
			events, err := watcher.Poll()
			if err != nil {
				a.log.Warn("inotify poll failed", "err", err)
			}
			overflow := false
			for _, ev := range events {
				if ev.Overflow {
					overflow = true
				}
			}
			if overflow {
				a.log.Warn("inotify queue overflow; reconciling all sources")
			}
		}
		if err := a.readSources(readers); err != nil {
			return err
		}
		if journalCollector != nil {
			if err := a.readJournal(journalCollector); err != nil {
				a.log.Warn("journal read failed", "err", err)
				journalStatus = "error"
				a.markDegraded("journal_read_failed")
			} else if journalStatus == "error" {
				journalStatus = "active"
				a.clearDegraded("journal_read_failed")
			}
		}
		a.refreshHealth(readers, journalStatus, sourceID)
		return nil
	}

	for {
		select {
		case <-ctx.Done():
			return a.flushReaders(readers)
		case <-discover.C:
			sources, err := a.discover(ctx)
			if err != nil {
				a.log.Error("discovery failed", "err", err)
				a.markDegraded("discovery_failed")
			} else {
				a.clearDegraded("discovery_failed")
				a.applySources(readers, sources, watcher)
			}
		case <-reconcile.C:
			if err := readAll(); err != nil {
				return err
			}
		}
	}
}

func (a *Agent) discover(ctx context.Context) ([]discovery.Candidate, error) {
	facts := discovery.HostFacts{Distribution: a.host.Distribution, Systemd: a.host.Systemd}
	var out []discovery.Candidate
	nginxDisc := nginx.Discoverer{ConfigPath: a.cfg.Collection.NginxConfig, AllowRoots: a.cfg.Collection.AllowRoots}
	found, err := nginxDisc.Detect(ctx, facts)
	if err != nil {
		a.log.Warn("nginx discovery failed", "err", err)
	}
	out = append(out, found...)
	for _, manual := range a.cfg.Collection.ManualPaths {
		resolved, err := paths.ResolveAllowed(manual, a.cfg.Collection.AllowRoots)
		cand := discovery.Candidate{
			SourceID: protocol.SourceID("file", manual), SourceType: "file", Service: "manual",
			Path: manual, DetectionMethod: "manual", ParserHint: "raw",
		}
		if err != nil {
			cand.AccessStatus = "denied"
			cand.Detail = err.Error()
		} else {
			cand.Path = resolved
			cand.SourceID = protocol.SourceID("file", resolved)
			cand.AccessStatus = "readable"
		}
		out = append(out, cand)
	}
	for _, cand := range out {
		if cand.SourceID == "" {
			continue
		}
		status := "discovered"
		if cand.AccessStatus == "denied" || cand.AccessStatus == "unsupported" || cand.AccessStatus == "not_found" {
			status = cand.AccessStatus
		}
		if err := a.store.UpsertSource(state.Source{
			ID: cand.SourceID, SourceType: cand.SourceType, Service: cand.Service, Path: cand.Path,
			JournalMatch: cand.JournalMatch, DetectionMethod: cand.DetectionMethod, ParserHint: cand.ParserHint,
			CollectionStatus: status, AccessStatus: cand.AccessStatus, Detail: cand.Detail,
		}); err != nil {
			return out, err
		}
	}
	return out, nil
}

func (a *Agent) applySources(readers map[string]*filecol.Manager, sources []discovery.Candidate, watcher *filewatcher.Watcher) {
	active := 0
	var dirs []string
	for _, src := range sources {
		if src.SourceType != "file" || src.Path == "" {
			continue
		}
		if src.AccessStatus == "unsupported" || src.AccessStatus == "denied" {
			a.setSource(src.SourceID, src.AccessStatus)
			continue
		}
		if active >= a.cfg.Collection.MaxConcurrentSources {
			a.setSource(src.SourceID, "degraded")
			break
		}
		if _, ok := readers[src.SourceID]; ok {
			active++
			dirs = append(dirs, filepath.Dir(src.Path))
			continue
		}
		manager := filecol.NewManager(filecol.Source{ID: src.SourceID, Path: src.Path, Service: src.Service, ParserHint: src.ParserHint}, filecol.Options{
			MaxRecordBytes:       a.cfg.Collection.MaxRecordBytes,
			ReadBufferBytes:      a.cfg.Collection.ReadBufferBytes,
			MaxReadBytesPerCycle: a.cfg.Collection.MaxReadBytesPerCycle,
			TailFromEndMinBytes:  a.cfg.Collection.TailFromEndMinBytes,
			MaxGenerations:       8,
			Hostname:             a.host.Hostname, BootID: a.host.BootID, AgentID: a.agentID,
			AllowRoots: a.cfg.Collection.AllowRoots,
		})
		if gens, err := a.store.ListGenerations(src.SourceID); err == nil && len(gens) > 0 {
			manager.Restore(gens)
		} else if cp, ok, err := a.store.Checkpoint(src.SourceID); err == nil && ok {
			manager.Restore([]state.Checkpoint{cp})
		}
		readers[src.SourceID] = manager
		a.setSource(src.SourceID, "discovered")
		dirs = append(dirs, filepath.Dir(src.Path))
		active++
	}
	if watcher != nil {
		watcher.ReconcileDirs(dirs)
	}
}

func (a *Agent) readSources(readers map[string]*filecol.Manager) error {
	stats, err := a.buf.Stats()
	if err != nil {
		return err
	}
	if stats.Corrupt {
		a.markDegraded("buffer_corrupt")
		a.health.SetStatus("degraded", stats.Detail, true)
		return nil
	}
	if stats.Full {
		a.markDegraded("buffer_full")
		for id := range readers {
			a.setSource(id, "paused_buffer_full")
		}
		return nil
	}
	a.clearDegraded("buffer_full")
	ids := make([]string, 0, len(readers))
	for id := range readers {
		ids = append(ids, id)
	}
	// Rotate the starting source so one hot file cannot always be read first.
	if len(ids) > 1 {
		start := int(time.Now().UnixNano() % int64(len(ids)))
		ids = append(ids[start:], ids[:start]...)
	}
	for _, id := range ids {
		reader := readers[id]
		res, readErr := reader.ReadAvailable()
		a.setSource(id, res.Status)
		if res.Rotated || res.Truncated {
			a.health.AddRotation()
		}
		events := append([]protocol.Event{}, res.Events...)
		events = append(events, res.Operational...)
		if len(events) > 0 {
			if err := a.persistEvents(id, events, res); err != nil {
				if errors.Is(err, buffer.ErrFull) || errors.Is(err, buffer.ErrDiskLow) {
					a.markDegraded(err.Error())
					a.setSource(id, "paused_buffer_full")
					return nil
				}
				return err
			}
		} else if readErr == nil {
			if err := a.saveCheckpointsIfDurable(res); err != nil {
				return err
			}
		}
		if readErr != nil {
			a.log.Warn("source read failed", "source_id", id, "err", readErr, "status", res.Status, "events_kept", len(events))
			if res.Status == "" || res.Status == "active" {
				a.setSource(id, "degraded")
			}
			continue
		}
	}
	return nil
}

func (a *Agent) persistEvents(sourceID string, events []protocol.Event, res filecol.ReadResult) error {
	if _, err := a.buf.Append(events); err != nil {
		return err
	}
	if err := a.buf.Sync(); err != nil {
		return err
	}
	if err := a.saveCheckpoints(res); err != nil {
		return err
	}
	a.health.AddRead(len(events))
	a.health.AddPersisted(len(events))
	a.health.AddBuffered(len(events))
	a.health.MarkRead()
	a.rememberPersisted(res)
	_ = sourceID
	return nil
}

func (a *Agent) rememberPersisted(res filecol.ReadResult) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, cp := range res.Checkpoints {
		if a.persisted[cp.SourceID] == nil {
			a.persisted[cp.SourceID] = map[int64]int64{}
		}
		a.persisted[cp.SourceID][cp.Generation] = cp.Offset
	}
}

func (a *Agent) saveCheckpointsIfDurable(res filecol.ReadResult) error {
	a.mu.Lock()
	for _, cp := range res.Checkpoints {
		saved, ok := a.persisted[cp.SourceID][cp.Generation]
		if !ok || cp.Offset > saved {
			// The in-memory reader may already have consumed bytes that were not
			// persisted. Do not publish that offset.
			a.mu.Unlock()
			return nil
		}
	}
	a.mu.Unlock()
	return a.saveCheckpoints(res)
}

func (a *Agent) saveCheckpoints(res filecol.ReadResult) error {
	seen := map[int64]bool{}
	for _, cp := range res.Checkpoints {
		if err := a.store.SaveGeneration(cp); err != nil {
			return err
		}
		seen[cp.Generation] = true
		if cp.State == "active" {
			if err := a.store.SaveCheckpoint(cp); err != nil {
				return err
			}
		}
	}
	if res.Checkpoint.SourceID != "" && len(res.Checkpoints) == 0 {
		if err := a.store.SaveCheckpoint(res.Checkpoint); err != nil {
			return err
		}
	}
	sourceID := res.Checkpoint.SourceID
	if sourceID == "" && len(res.Checkpoints) > 0 {
		sourceID = res.Checkpoints[0].SourceID
	}
	if sourceID != "" {
		existing, err := a.store.ListGenerations(sourceID)
		if err != nil {
			return err
		}
		for _, cp := range existing {
			if !seen[cp.Generation] && cp.State != "drained" {
				cp.State = "drained"
				if err := a.store.SaveGeneration(cp); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (a *Agent) readJournal(c *journal.Collector) error {
	events, cursor, err := c.ReadBatch(a.cfg.Sender.BatchSize)
	if len(events) > 0 {
		if _, appendErr := a.buf.Append(events); appendErr != nil {
			return appendErr
		}
		if syncErr := a.buf.Sync(); syncErr != nil {
			return syncErr
		}
		if saveErr := a.store.SaveCheckpoint(state.Checkpoint{SourceID: events[0].SourceID, Generation: 1, JournalCursor: cursor}); saveErr != nil {
			return saveErr
		}
		a.health.AddRead(len(events))
		a.health.AddPersisted(len(events))
		a.health.AddBuffered(len(events))
		a.health.MarkRead()
	}
	return err
}

func (a *Agent) flushReaders(readers map[string]*filecol.Manager) error {
	var first error
	for id, reader := range readers {
		res, err := reader.Drain()
		events := append([]protocol.Event{}, res.Events...)
		events = append(events, res.Operational...)
		if len(events) > 0 {
			if persistErr := a.persistEvents(id, events, res); persistErr != nil && first == nil {
				first = persistErr
			}
		}
		if err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (a *Agent) refreshHealth(readers map[string]*filecol.Manager, journalStatus, journalID string) {
	stats, err := a.buf.Stats()
	if err != nil {
		a.markDegraded("buffer_stats_failed")
		return
	}
	a.health.SetBuffer(stats.SizeBytes, stats.OldestAge, stats.Corrupt)
	sources := map[string]string{}
	active, failed, draining := 0, 0, 0
	var oldestRead time.Time
	a.mu.Lock()
	for id, status := range a.sources {
		sources[id] = status
	}
	a.mu.Unlock()
	for id, reader := range readers {
		status := reader.Status()
		sources[id] = status
		switch status {
		case "active":
			active++
		case "draining":
			draining++
			active++
		case "discovered":
			// Discovered is not healthy until the first successful open.
		default:
			failed++
		}
		if t := reader.LastReadAt(); !t.IsZero() && (oldestRead.IsZero() || t.Before(oldestRead)) {
			oldestRead = t
		}
	}
	if journalID != "" && a.cfg.Collection.JournalEnabled {
		sources[journalID] = journalStatus
		switch journalStatus {
		case "active":
			active++
		default:
			failed++
		}
	}
	if !oldestRead.IsZero() {
		a.health.SetReadLag(time.Since(oldestRead))
	}
	status := "running"
	detail := ""
	paused := stats.Full
	a.mu.Lock()
	degraded := a.degraded
	a.mu.Unlock()
	if stats.Warn || stats.Full || stats.Corrupt || failed > 0 || draining > 0 || degraded != "" {
		status = "degraded"
		detail = degraded
		if stats.Corrupt {
			detail = stats.Detail
		} else if stats.Full {
			detail = "buffer_full"
		}
	}
	a.health.SetSources(len(sources), active, failed, draining, sources)
	a.health.SetStatus(status, detail, paused)
}

func (a *Agent) persistOperational(sourceID, kind string) error {
	now := time.Now().UTC()
	ev := protocol.Event{
		EventID:       protocol.EventID(a.agentID, sourceID, 1, kind+now.Format(time.RFC3339Nano), kind),
		SchemaVersion: protocol.SchemaVersion, AgentID: a.agentID, SourceID: sourceID,
		Hostname: a.host.Hostname, BootID: a.host.BootID, Service: "agent", SourceType: "journal",
		Timestamp: now, ObservedAt: now, Message: kind, RawMessage: kind, Operational: true,
	}
	if _, err := a.buf.Append([]protocol.Event{ev}); err != nil {
		return err
	}
	return a.buf.Sync()
}

func (a *Agent) markDegraded(reason string) {
	a.mu.Lock()
	a.degraded = reason
	a.mu.Unlock()
	a.health.SetStatus("degraded", reason, reason == "buffer_full" || reason == "buffer_corrupt")
}

func (a *Agent) clearDegraded(reason string) {
	a.mu.Lock()
	if a.degraded == reason {
		a.degraded = ""
	}
	a.mu.Unlock()
}

func (a *Agent) setSource(id, status string) {
	if id == "" || status == "" {
		return
	}
	a.mu.Lock()
	a.sources[id] = status
	a.mu.Unlock()
}

func (a *Agent) String() string {
	return fmt.Sprintf("agent %s", a.agentID)
}
