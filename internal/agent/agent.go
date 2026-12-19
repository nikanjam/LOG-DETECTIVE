package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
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

type Agent struct {
	cfg     config.Config
	log     *slog.Logger
	store   *state.Store
	buf     *buffer.Buffer
	health  *health.Registry
	host    hostinfo.Info
	agentID string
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
	defer store.Close()
	agentID, err := identity.LoadOrCreate(cfg.Agent.DataDir, store)
	if err != nil {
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
		return err
	}
	defer buf.Close()

	reg := health.New(agentID, version.Agent, version.Protocol, host.Hostname, host.BootID)
	srv := &http.Server{Addr: cfg.Health.Listen, Handler: reg.Handler()}
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("health server stopped", "err", err)
		}
	}()
	defer srv.Close()

	snd, err := sender.New(buf, store, sender.Options{
		Endpoint: cfg.Sender.Endpoint, BatchSize: cfg.Sender.BatchSize, BatchMaxBytes: cfg.Sender.BatchMaxBytes,
		Timeout: cfg.Sender.Timeout, RetryMaxInterval: cfg.Sender.RetryMaxInterval,
		CAFile: cfg.Sender.CAFile, CertFile: cfg.Sender.CertFile, KeyFile: cfg.Sender.KeyFile,
		InsecureSkipVerify: cfg.Sender.InsecureSkipVerify, AgentID: agentID,
	})
	if err != nil {
		return err
	}

	a := &Agent{cfg: cfg, log: log, store: store, buf: buf, health: reg, host: host, agentID: agentID}
	reg.SetStatus("running", "", false)
	log.Info("agent started", "agent_id", agentID, "hostname", host.Hostname, "distribution", host.Distribution)

	errCh := make(chan error, 3)
	go func() { errCh <- a.collectLoop(ctx) }()
	go func() { errCh <- a.sendLoop(ctx, snd) }()
	go func() { errCh <- a.syncLoop(ctx) }()

	select {
	case <-ctx.Done():
		reg.SetStatus("stopping", "", false)
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = snd.SendOnce(shutdownCtx)
		_ = buf.Sync()
		return nil
	case err := <-errCh:
		return err
	}
}

func (a *Agent) syncLoop(ctx context.Context) error {
	t := time.NewTicker(a.cfg.Buffer.FsyncInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			if err := a.buf.Sync(); err != nil {
				a.log.Error("buffer sync failed", "err", err)
			}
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
			a.health.SetStatus("degraded", "send failed", false)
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
			a.health.SetStatus("running", "", false)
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
	readers := map[string]*filecol.Reader{}
	defer func() {
		for _, r := range readers {
			_ = r.Close()
		}
	}()

	var journalCollector *journal.Collector
	var journalNative *journal.Native
	if a.cfg.Collection.JournalEnabled && journal.Available() {
		journalNative = journal.NewNative()
		sourceID := protocol.SourceID("journal", "system")
		journalCollector = journal.NewCollector(journalNative, a.agentID, sourceID, a.host.Hostname, a.host.BootID)
		if cp, ok, err := a.store.Checkpoint(sourceID); err == nil && ok {
			journalCollector.Restore(cp.JournalCursor)
		}
		if gap, err := journalCollector.Start(); err != nil {
			a.log.Warn("journal collector unavailable", "err", err)
			journalCollector = nil
		} else if gap {
			a.log.Warn("journal gap detected after cursor seek")
			_ = a.persistOperational(sourceID, "journal_gap")
		}
		if journalNative != nil && journalCollector == nil {
			_ = journalNative.Close()
		} else if journalCollector != nil {
			defer journalNative.Close()
		}
	}

	discover := time.NewTicker(a.cfg.Collection.DiscoveryInterval)
	reconcile := time.NewTicker(a.cfg.Collection.ReconcileInterval)
	defer discover.Stop()
	defer reconcile.Stop()

	sources, err := a.discover(ctx)
	if err != nil {
		a.log.Error("initial discovery failed", "err", err)
	}
	a.applySources(readers, sources, watcher)

	for {
		select {
		case <-ctx.Done():
			return a.flushReaders(readers)
		case <-discover.C:
			sources, err := a.discover(ctx)
			if err != nil {
				a.log.Error("discovery failed", "err", err)
			} else {
				a.applySources(readers, sources, watcher)
			}
		case <-reconcile.C:
			if watcher != nil {
				events, err := watcher.Poll()
				if err != nil {
					a.log.Warn("inotify poll failed", "err", err)
				}
				for _, ev := range events {
					if ev.Overflow {
						a.log.Warn("inotify queue overflow; reconciling all sources")
					}
				}
			}
			if err := a.readSources(readers); err != nil {
				return err
			}
			if journalCollector != nil {
				if err := a.readJournal(journalCollector); err != nil {
					a.log.Warn("journal read failed", "err", err)
				}
			}
			a.refreshHealth(readers)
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
		_ = a.store.UpsertSource(state.Source{
			ID: cand.SourceID, SourceType: cand.SourceType, Service: cand.Service, Path: cand.Path,
			JournalMatch: cand.JournalMatch, DetectionMethod: cand.DetectionMethod, ParserHint: cand.ParserHint,
			CollectionStatus: "discovered", AccessStatus: cand.AccessStatus, Detail: cand.Detail,
		})
	}
	return out, nil
}

func (a *Agent) applySources(readers map[string]*filecol.Reader, sources []discovery.Candidate, watcher *filewatcher.Watcher) {
	active := 0
	for _, src := range sources {
		if src.SourceType != "file" || src.Path == "" || src.AccessStatus == "unsupported" || src.AccessStatus == "denied" {
			continue
		}
		if active >= a.cfg.Collection.MaxConcurrentSources {
			break
		}
		if _, ok := readers[src.SourceID]; ok {
			active++
			continue
		}
		reader := filecol.NewReader(filecol.Source{ID: src.SourceID, Path: src.Path, Service: src.Service, ParserHint: src.ParserHint}, filecol.Options{
			MaxRecordBytes:       a.cfg.Collection.MaxRecordBytes,
			ReadBufferBytes:      a.cfg.Collection.ReadBufferBytes,
			MaxReadBytesPerCycle: a.cfg.Collection.MaxReadBytesPerCycle,
			TailFromEndMinBytes:  a.cfg.Collection.TailFromEndMinBytes,
			Hostname:             a.host.Hostname, BootID: a.host.BootID, AgentID: a.agentID,
		})
		if cp, ok, err := a.store.Checkpoint(src.SourceID); err == nil && ok {
			reader.Restore(cp)
		}
		readers[src.SourceID] = reader
		if watcher != nil {
			_ = watcher.AddDir(filepath.Dir(src.Path))
		}
		active++
	}
}

func (a *Agent) readSources(readers map[string]*filecol.Reader) error {
	stats, err := a.buf.Stats()
	if err != nil {
		return err
	}
	if stats.Full {
		a.health.SetStatus("degraded", "buffer_full", true)
		return nil
	}
	for id, reader := range readers {
		res, err := reader.ReadAvailable()
		if err != nil {
			a.log.Warn("source read failed", "source_id", id, "err", err, "status", res.Status)
			continue
		}
		if res.Rotated || res.Truncated {
			a.health.AddRotation()
		}
		if len(res.Events) == 0 {
			continue
		}
		if _, err := a.buf.Append(res.Events); err != nil {
			if errors.Is(err, buffer.ErrFull) || errors.Is(err, buffer.ErrDiskLow) {
				a.health.SetStatus("degraded", err.Error(), true)
				return nil
			}
			return err
		}
		if err := a.buf.Sync(); err != nil {
			return err
		}
		if err := a.store.SaveCheckpoint(res.Checkpoint); err != nil {
			return err
		}
		a.health.AddRead(len(res.Events))
		a.health.AddBuffered(len(res.Events))
	}
	return nil
}

func (a *Agent) readJournal(c *journal.Collector) error {
	events, cursor, err := c.ReadBatch(a.cfg.Sender.BatchSize)
	if err != nil {
		return err
	}
	if len(events) == 0 {
		return nil
	}
	if _, err := a.buf.Append(events); err != nil {
		return err
	}
	if err := a.buf.Sync(); err != nil {
		return err
	}
	return a.store.SaveCheckpoint(state.Checkpoint{SourceID: events[0].SourceID, Generation: 1, JournalCursor: cursor})
}

func (a *Agent) flushReaders(readers map[string]*filecol.Reader) error {
	for _, reader := range readers {
		res, err := reader.Drain()
		if err != nil {
			continue
		}
		if len(res.Events) == 0 {
			continue
		}
		if _, err := a.buf.Append(res.Events); err != nil {
			return err
		}
		if err := a.buf.Sync(); err != nil {
			return err
		}
		if err := a.store.SaveCheckpoint(res.Checkpoint); err != nil {
			return err
		}
	}
	return nil
}

func (a *Agent) refreshHealth(readers map[string]*filecol.Reader) {
	stats, _ := a.buf.Stats()
	a.health.SetBuffer(stats.SizeBytes, stats.OldestAge)
	sources := map[string]string{}
	active, failed := 0, 0
	for id := range readers {
		sources[id] = "active"
		active++
	}
	status := "running"
	paused := stats.Full
	if stats.Warn || stats.Full || stats.Corrupt {
		status = "degraded"
	}
	a.health.SetSources(len(readers), active, failed, sources)
	a.health.SetStatus(status, "", paused)
}

func (a *Agent) persistOperational(sourceID, kind string) error {
	ev := protocol.Event{
		EventID:       protocol.EventID(a.agentID, sourceID, 1, kind+time.Now().UTC().Format(time.RFC3339Nano), kind),
		SchemaVersion: protocol.SchemaVersion, AgentID: a.agentID, SourceID: sourceID,
		Hostname: a.host.Hostname, BootID: a.host.BootID, Service: "agent", SourceType: "journal",
		ObservedAt: time.Now().UTC(), Message: kind, RawMessage: kind, Operational: true,
	}
	if _, err := a.buf.Append([]protocol.Event{ev}); err != nil {
		return err
	}
	return a.buf.Sync()
}

func (a *Agent) String() string {
	return fmt.Sprintf("agent %s", a.agentID)
}
