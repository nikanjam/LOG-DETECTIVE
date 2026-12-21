package health

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

type Snapshot struct {
	Status                 string            `json:"status"`
	AgentID                string            `json:"agent_id"`
	Version                string            `json:"version"`
	Protocol               string            `json:"protocol"`
	Hostname               string            `json:"hostname"`
	BootID                 string            `json:"boot_id"`
	UptimeSeconds          float64           `json:"agent_uptime_seconds"`
	SourcesTotal           int               `json:"agent_sources_total"`
	SourcesActive          int               `json:"agent_sources_active"`
	SourcesFailed          int               `json:"agent_sources_failed"`
	SourcesDraining        int               `json:"agent_sources_draining"`
	EventsRead             uint64            `json:"agent_events_read_total"`
	EventsPersisted        uint64            `json:"agent_events_persisted_total"`
	EventsBuffered         uint64            `json:"agent_events_buffered_total"`
	EventsSent             uint64            `json:"agent_events_sent_total"`
	EventsReplayed         uint64            `json:"agent_events_replayed_total"`
	EventsDropped          uint64            `json:"agent_events_dropped_total"`
	BufferSizeBytes        int64             `json:"agent_buffer_size_bytes"`
	BufferOldestAgeSeconds float64           `json:"agent_buffer_oldest_event_age_seconds"`
	BufferCorrupt          bool              `json:"agent_buffer_corrupt"`
	SourceReadLagSeconds   float64           `json:"agent_source_read_lag_seconds"`
	RotationDetected       uint64            `json:"agent_rotation_detected_total"`
	JournalGaps            uint64            `json:"agent_journal_gaps_total"`
	LastSuccessfulRead     string            `json:"agent_last_successful_read_timestamp"`
	LastSuccessfulSend     string            `json:"agent_last_successful_send_timestamp"`
	CollectionPaused       bool              `json:"collection_paused"`
	CollectionGuaranteed   bool              `json:"collection_guaranteed"`
	Detail                 string            `json:"detail,omitempty"`
	Sources                map[string]string `json:"sources,omitempty"`
}

type Registry struct {
	started time.Time
	mu      sync.Mutex
	snap    Snapshot

	read      atomic.Uint64
	persisted atomic.Uint64
	buffered  atomic.Uint64
	sent      atomic.Uint64
	replayed  atomic.Uint64
	dropped   atomic.Uint64
	rotations atomic.Uint64
	gaps      atomic.Uint64
}

func New(agentID, version, protocol, hostname, bootID string) *Registry {
	return &Registry{
		started: time.Now(),
		snap: Snapshot{
			Status: "starting", AgentID: agentID, Version: version, Protocol: protocol,
			Hostname: hostname, BootID: bootID, Sources: map[string]string{},
		},
	}
}

func (r *Registry) AddRead(n int)      { r.read.Add(uint64(n)) }
func (r *Registry) AddPersisted(n int) { r.persisted.Add(uint64(n)) }
func (r *Registry) AddBuffered(n int)  { r.buffered.Add(uint64(n)) }
func (r *Registry) AddSent(n int)      { r.sent.Add(uint64(n)) }
func (r *Registry) AddReplay(n int)    { r.replayed.Add(uint64(n)) }
func (r *Registry) AddDropped(n int)   { r.dropped.Add(uint64(n)) }
func (r *Registry) AddRotation()       { r.rotations.Add(1) }
func (r *Registry) AddJournalGap()     { r.gaps.Add(1) }

func (r *Registry) SetStatus(status, detail string, paused bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.snap.Status = status
	r.snap.Detail = detail
	r.snap.CollectionPaused = paused
	r.snap.CollectionGuaranteed = status == "running" && !paused
}

func (r *Registry) SetSources(total, active, failed, draining int, sources map[string]string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.snap.SourcesTotal = total
	r.snap.SourcesActive = active
	r.snap.SourcesFailed = failed
	r.snap.SourcesDraining = draining
	copied := make(map[string]string, len(sources))
	for k, v := range sources {
		copied[k] = v
	}
	r.snap.Sources = copied
}

func (r *Registry) SetBuffer(size int64, oldest time.Duration, corrupt bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.snap.BufferSizeBytes = size
	r.snap.BufferOldestAgeSeconds = oldest.Seconds()
	r.snap.BufferCorrupt = corrupt
}

func (r *Registry) SetReadLag(lag time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.snap.SourceReadLagSeconds = lag.Seconds()
}

func (r *Registry) MarkRead() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.snap.LastSuccessfulRead = time.Now().UTC().Format(time.RFC3339Nano)
}

func (r *Registry) MarkSend() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.snap.LastSuccessfulSend = time.Now().UTC().Format(time.RFC3339Nano)
}

func (r *Registry) Snapshot() Snapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.snap
	s.UptimeSeconds = time.Since(r.started).Seconds()
	s.EventsRead = r.read.Load()
	s.EventsPersisted = r.persisted.Load()
	s.EventsBuffered = r.buffered.Load()
	s.EventsSent = r.sent.Load()
	s.EventsReplayed = r.replayed.Load()
	s.EventsDropped = r.dropped.Load()
	s.RotationDetected = r.rotations.Load()
	s.JournalGaps = r.gaps.Load()
	return s
}

func (r *Registry) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		snap := r.Snapshot()
		w.Header().Set("Content-Type", "application/json")
		if snap.Status != "running" || snap.CollectionPaused || snap.BufferCorrupt || !snap.CollectionGuaranteed {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		_ = json.NewEncoder(w).Encode(snap)
	})
	mux.HandleFunc("/metrics", func(w http.ResponseWriter, _ *http.Request) {
		s := r.Snapshot()
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		fmt.Fprintf(w, "agent_uptime_seconds %f\n", s.UptimeSeconds)
		fmt.Fprintf(w, "agent_sources_total %d\n", s.SourcesTotal)
		fmt.Fprintf(w, "agent_sources_active %d\n", s.SourcesActive)
		fmt.Fprintf(w, "agent_sources_failed %d\n", s.SourcesFailed)
		fmt.Fprintf(w, "agent_sources_draining %d\n", s.SourcesDraining)
		fmt.Fprintf(w, "agent_events_read_total %d\n", s.EventsRead)
		fmt.Fprintf(w, "agent_events_persisted_total %d\n", s.EventsPersisted)
		fmt.Fprintf(w, "agent_events_buffered_total %d\n", s.EventsBuffered)
		fmt.Fprintf(w, "agent_events_sent_total %d\n", s.EventsSent)
		fmt.Fprintf(w, "agent_events_replayed_total %d\n", s.EventsReplayed)
		fmt.Fprintf(w, "agent_events_dropped_total %d\n", s.EventsDropped)
		fmt.Fprintf(w, "agent_buffer_size_bytes %d\n", s.BufferSizeBytes)
		fmt.Fprintf(w, "agent_buffer_oldest_event_age_seconds %f\n", s.BufferOldestAgeSeconds)
		fmt.Fprintf(w, "agent_source_read_lag_seconds %f\n", s.SourceReadLagSeconds)
		fmt.Fprintf(w, "agent_rotation_detected_total %d\n", s.RotationDetected)
		fmt.Fprintf(w, "agent_journal_gaps_total %d\n", s.JournalGaps)
		fmt.Fprintf(w, "agent_buffer_corrupt %d\n", boolMetric(s.BufferCorrupt))
	})
	return mux
}

func boolMetric(v bool) int {
	if v {
		return 1
	}
	return 0
}
