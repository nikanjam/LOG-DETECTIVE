package file

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nikanjam/LOG-DETECTIVE/internal/fileid"

	"github.com/nikanjam/LOG-DETECTIVE/internal/protocol"
	"github.com/nikanjam/LOG-DETECTIVE/internal/state"
)

// Manager owns every open generation of one logical file source.
//
// Terminal drain condition: a draining generation is closed only when its open
// descriptor is at EOF, the file size has not grown, and either no incomplete
// record remains or two consecutive reconciliations observe that same EOF.
// If the inode disappears before unread bytes can be read, the generation is
// closed and a source_gap operational event is emitted. Those unread bytes
// cannot be reconstructed.
type Manager struct {
	opts       Options
	src        Source
	gens       []*Reader
	nextGen    int64
	rotations  int
	status     string
	detail     string
	lastReadAt time.Time
	consumed   map[string]string
}

func NewManager(src Source, opts Options) *Manager {
	if opts.MaxGenerations < 2 {
		opts.MaxGenerations = 8
	}
	return &Manager{opts: opts, src: src, nextGen: 1, status: "discovered", consumed: map[string]string{}}
}

func (m *Manager) Close() error {
	var first error
	for _, g := range m.gens {
		if err := g.Close(); err != nil && first == nil {
			first = err
		}
	}
	m.gens = nil
	return first
}

func (m *Manager) Status() string        { return m.status }
func (m *Manager) Detail() string        { return m.detail }
func (m *Manager) Rotations() int        { return m.rotations }
func (m *Manager) LastReadAt() time.Time { return m.lastReadAt }
func (m *Manager) OpenGenerations() int  { return len(m.gens) }
func (m *Manager) DrainingCount() int {
	n := 0
	for _, g := range m.gens {
		if g.draining {
			n++
		}
	}
	return n
}

func (m *Manager) Restore(checkpoints []state.Checkpoint) {
	if len(checkpoints) == 0 {
		return
	}
	m.gens = nil
	for _, cp := range checkpoints {
		r := NewReader(m.src, m.opts)
		if cp.State == "drained" {
			m.consumed[inodeKey(cp.Device, cp.Inode)] = cp.Fingerprint
			if cp.Generation >= m.nextGen {
				m.nextGen = cp.Generation + 1
			}
			continue
		}
		r.Restore(cp)
		m.gens = append(m.gens, r)
		if cp.Generation >= m.nextGen {
			m.nextGen = cp.Generation + 1
		}
	}
}

func (m *Manager) ReadAvailable() (ReadResult, error) {
	if err := m.ensureActive(); err != nil {
		res := m.snapshot(nil, nil)
		res.Status = m.status
		res.Detail = m.detail
		// A failed open of the current generation must not hide events already
		// read from an older generation in this same cycle.
		events, _, readErr := m.readGenerations()
		ops, closedNow := m.closeDrained()
		res.Events = events
		res.Operational = ops
		res.Closed = closedNow
		res.Checkpoints = m.checkpoints()
		if len(res.Checkpoints) > 0 {
			res.Checkpoint = res.Checkpoints[len(res.Checkpoints)-1]
		}
		if readErr != nil {
			return res, readErr
		}
		return res, err
	}
	rotated, truncated, gap, rotErr := m.detectRotation()
	m.attachRotatedSiblings()
	events, closed, readErr := m.readGenerations()
	if len(events) > 0 {
		m.lastReadAt = time.Now().UTC()
	}
	ops, closedNow := m.closeDrained()
	res := m.snapshot(events, ops)
	res.Rotated = rotated
	res.Truncated = truncated
	res.Gap = gap
	res.Closed = append(closed, closedNow...)
	if readErr != nil {
		return res, readErr
	}
	if rotErr != nil {
		res.Status = m.status
		res.Detail = rotErr.Error()
		return res, rotErr
	}
	return res, nil
}

func (m *Manager) Drain() (ReadResult, error) {
	var all []protocol.Event
	var ops []protocol.Event
	var last ReadResult
	for i := 0; i < 10000; i++ {
		res, err := m.ReadAvailable()
		last = res
		all = append(all, res.Events...)
		ops = append(ops, res.Operational...)
		if err != nil {
			last.Events = all
			last.Operational = ops
			return last, err
		}
		if len(res.Events) == 0 && m.DrainingCount() == 0 {
			last.Events = all
			last.Operational = ops
			return last, nil
		}
	}
	last.Events = all
	last.Operational = ops
	return last, fmt.Errorf("drain exceeded cycle limit for %s", m.src.Path)
}

func (m *Manager) ensureActive() error {
	if m.active() != nil {
		return nil
	}
	r := NewReader(m.src, m.opts)
	r.gen = m.nextGen
	m.nextGen++
	if err := r.ensureOpen(); err != nil {
		m.status = r.status
		m.detail = r.detail
		return err
	}
	m.gens = append(m.gens, r)
	m.status = r.status
	m.detail = r.detail
	return nil
}

func (m *Manager) detectRotation() (bool, bool, bool, error) {
	active := m.active()
	if active == nil {
		return false, false, false, nil
	}
	if err := active.ensureOpen(); err != nil {
		m.status = active.status
		m.detail = active.detail
		return false, false, false, err
	}
	rotated, truncated, gap, err := active.reconcileIdentity()
	if err != nil {
		m.status = active.status
		m.detail = active.detail
		return rotated, truncated, gap, err
	}
	if truncated || gap {
		m.rotations++
	}
	if !rotated {
		m.status = active.status
		m.detail = active.detail
		return false, truncated, gap, nil
	}
	if len(m.gens) >= m.opts.MaxGenerations {
		m.status = "degraded"
		m.detail = "generation limit reached; old descriptors remain open"
		return true, truncated, gap, fmt.Errorf("generation limit reached for %s", m.src.Path)
	}
	active.MarkDraining()
	m.rotations++
	next := NewReader(m.src, m.opts)
	next.gen = m.nextGen
	m.nextGen++
	next.bootstrap = "beginning"
	if err := next.ensureOpen(); err != nil {
		m.status = "degraded"
		m.detail = err.Error()
		return true, truncated, gap, err
	}
	m.gens = append(m.gens, next)
	m.status = "draining"
	m.detail = "old generation draining"
	return true, truncated, gap, nil
}

func (m *Manager) readGenerations() ([]protocol.Event, []int64, error) {
	if len(m.gens) == 0 {
		return nil, nil, nil
	}
	budget := m.opts.MaxReadBytesPerCycle
	if budget <= 0 {
		budget = 1 << 20
	}
	activeBudget := budget
	drainBudget := 0
	if m.DrainingCount() > 0 {
		activeBudget = budget / 2
		if activeBudget < m.opts.ReadBufferBytes {
			activeBudget = m.opts.ReadBufferBytes
		}
		drainBudget = budget - activeBudget
		if drainBudget < m.opts.ReadBufferBytes {
			drainBudget = m.opts.ReadBufferBytes
		}
	}
	var events []protocol.Event
	var firstErr error
	// Drain older generations first, but keep a reserved budget for the active file.
	remainingDrain := drainBudget
	for _, g := range m.gens {
		if !g.draining {
			continue
		}
		if remainingDrain <= 0 {
			break
		}
		if err := g.ensureOpen(); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			if os.IsNotExist(err) {
				g.status = "missing"
				g.detail = "draining generation is no longer readable"
			}
			continue
		}
		chunk, err := g.readLimit(remainingDrain)
		events = append(events, chunk...)
		remainingDrain -= estimateRead(chunk, m.opts.ReadBufferBytes)
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if active := m.active(); active != nil {
		if err := active.ensureOpen(); err != nil {
			if firstErr == nil {
				firstErr = err
			}
		} else {
			chunk, err := active.readLimit(activeBudget)
			events = append(events, chunk...)
			if err != nil && firstErr == nil {
				firstErr = err
			}
			// Unused active budget can continue draining so a quiet new file
			// does not leave old data unread forever.
			if remaining := budget - activeBudget; remaining > 0 && m.DrainingCount() > 0 && len(chunk) == 0 {
				for _, g := range m.gens {
					if !g.draining || remaining <= 0 {
						continue
					}
					more, err := g.readLimit(remaining)
					events = append(events, more...)
					remaining -= m.opts.ReadBufferBytes
					if err != nil && firstErr == nil {
						firstErr = err
					}
				}
			}
		}
	}
	return events, nil, firstErr
}

func (m *Manager) closeDrained() ([]protocol.Event, []int64) {
	var ops []protocol.Event
	var closed []int64
	kept := m.gens[:0]
	for _, g := range m.gens {
		if !g.draining {
			kept = append(kept, g)
			continue
		}
		if g.file == nil {
			if g.status == "missing" {
				ops = append(ops, m.gapEvent(g, "generation_lost"))
				closed = append(closed, g.gen)
				m.rememberConsumed(g)
				_ = g.Close()
				continue
			}
			kept = append(kept, g)
			continue
		}
		if g.fullyDrained() {
			if g.framer.IncompleteBytes() > 0 {
				ops = append(ops, m.gapEvent(g, "incomplete_record_at_generation_end"))
			}
			closed = append(closed, g.gen)
			m.rememberConsumed(g)
			_ = g.Close()
			continue
		}
		kept = append(kept, g)
	}
	m.gens = kept
	if m.active() != nil && m.DrainingCount() == 0 && m.status != "degraded" {
		m.status = m.active().status
		m.detail = m.active().detail
	} else if m.DrainingCount() > 0 {
		m.status = "draining"
	}
	return ops, closed
}

// attachRotatedSiblings opens rotated copies that still exist beside the active
// path. This recovers generations that were renamed more than once between
// reconcile cycles, before the agent could open them.
func (m *Manager) attachRotatedSiblings() {
	dir := filepath.Dir(m.src.Path)
	base := filepath.Base(m.src.Path)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	activeID := fileid.Identity{}
	if active := m.active(); active != nil {
		activeID = active.id
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if name == base || !(strings.HasPrefix(name, base+".") || strings.HasPrefix(name, base+"-")) {
			continue
		}
		path := filepath.Join(dir, name)
		id, err := fileid.Stat(path)
		if err != nil {
			continue
		}
		if activeID.Inode != 0 && fileid.SameFile(activeID, id) {
			continue
		}
		if m.alreadyConsumed(id) || m.tracks(id) {
			continue
		}
		if len(m.gens) >= m.opts.MaxGenerations {
			m.status = "degraded"
			m.detail = "generation limit reached while attaching rotated siblings"
			return
		}
		r := NewReader(m.src, m.opts)
		r.gen = m.nextGen
		m.nextGen++
		r.openPath = path
		r.bootstrap = "beginning"
		r.MarkDraining()
		if err := r.ensureOpen(); err != nil {
			continue
		}
		m.gens = append(m.gens, r)
		m.rotations++
	}
}

func (m *Manager) tracks(id fileid.Identity) bool {
	for _, g := range m.gens {
		if g.id.Inode != 0 && fileid.SameFile(g.id, id) {
			return true
		}
	}
	return false
}

func inodeKey(dev, inode uint64) string {
	return fmt.Sprintf("%d:%d", dev, inode)
}

func (m *Manager) rememberConsumed(g *Reader) {
	fp := g.id.Fingerprint
	if g.file != nil {
		if fresh, err := fileid.FromFile(g.openPath, g.file); err == nil {
			fp = fresh.Fingerprint
			_, _ = g.file.Seek(g.offset, 0)
		}
	}
	m.consumed[inodeKey(g.id.Device, g.id.Inode)] = fp
}

func (m *Manager) alreadyConsumed(id fileid.Identity) bool {
	fp, ok := m.consumed[inodeKey(id.Device, id.Inode)]
	if !ok {
		return false
	}
	return fp == "" || id.Fingerprint == "" || fp == id.Fingerprint
}

func (m *Manager) active() *Reader {
	for i := len(m.gens) - 1; i >= 0; i-- {
		if !m.gens[i].draining {
			return m.gens[i]
		}
	}
	return nil
}

func (m *Manager) checkpoints() []state.Checkpoint {
	out := make([]state.Checkpoint, 0, len(m.gens))
	for _, g := range m.gens {
		out = append(out, g.checkpoint())
	}
	return out
}

func (m *Manager) snapshot(events, ops []protocol.Event) ReadResult {
	cps := m.checkpoints()
	res := ReadResult{
		Events:      events,
		Operational: ops,
		Checkpoints: cps,
		Status:      m.status,
		Detail:      m.detail,
	}
	if len(cps) > 0 {
		res.Checkpoint = cps[len(cps)-1]
		for _, cp := range cps {
			if cp.State == "active" {
				res.Checkpoint = cp
			}
		}
	}
	return res
}

func (m *Manager) gapEvent(g *Reader, kind string) protocol.Event {
	now := time.Now().UTC()
	return protocol.Event{
		EventID:          protocol.EventID(m.opts.AgentID, m.src.ID, g.gen, kind, kind),
		SchemaVersion:    protocol.SchemaVersion,
		AgentID:          m.opts.AgentID,
		SourceID:         m.src.ID,
		SourceGeneration: g.gen,
		Hostname:         m.opts.Hostname,
		BootID:           m.opts.BootID,
		Service:          m.src.Service,
		SourceType:       "file",
		Timestamp:        now,
		ObservedAt:       now,
		Message:          kind,
		RawMessage:       kind,
		FilePath:         m.src.Path,
		FileDevice:       g.id.Device,
		FileInode:        g.id.Inode,
		Operational:      true,
	}
}

func estimateRead(events []protocol.Event, fallback int) int {
	if len(events) == 0 {
		return fallback
	}
	n := 0
	for _, ev := range events {
		n += len(ev.RawMessage) + 1
	}
	if n < fallback {
		return fallback
	}
	return n
}
