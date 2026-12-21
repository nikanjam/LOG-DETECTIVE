package journal

import (
	"time"

	"github.com/nikanjam/LOG-DETECTIVE/internal/protocol"
	"github.com/nikanjam/LOG-DETECTIVE/internal/redaction"
)

type Entry struct {
	Cursor    string
	Message   string
	BootID    string
	Transport string
	Unit      string
	Priority  string
	Realtime  time.Time
}

type Reader interface {
	Open() error
	SeekCursor(cursor string) error
	SeekTail() error
	TestCursor(cursor string) (bool, error)
	Next() (bool, error)
	Current() (Entry, error)
	Wait(timeout time.Duration) error
	Close() error
}

type Collector struct {
	reader      Reader
	agentID     string
	sourceID    string
	hostname    string
	bootID      string
	cursor      string
	emitCurrent bool
	redactor    *redaction.Redactor
}

func NewCollector(reader Reader, agentID, sourceID, hostname, bootID string) *Collector {
	return &Collector{
		reader: reader, agentID: agentID, sourceID: sourceID,
		hostname: hostname, bootID: bootID, redactor: redaction.New(),
	}
}

func (c *Collector) Restore(cursor string) { c.cursor = cursor }

func (c *Collector) Cursor() string { return c.cursor }

func (c *Collector) Start() (gap bool, err error) {
	if err := c.reader.Open(); err != nil {
		return false, err
	}
	if c.cursor == "" {
		// First start tails the journal. Historical entries are not replayed.
		if err := c.reader.SeekTail(); err != nil {
			return false, err
		}
		return false, nil
	}
	if err := c.reader.SeekCursor(c.cursor); err != nil {
		return false, err
	}
	ok, err := c.reader.Next()
	if err != nil {
		return false, err
	}
	if !ok {
		return false, nil
	}
	matched, err := c.reader.TestCursor(c.cursor)
	if err != nil {
		return false, err
	}
	if !matched {
		// The saved entry is gone. The nearest entry has not been collected yet.
		c.emitCurrent = true
		return true, nil
	}
	return false, nil
}

func (c *Collector) ReadBatch(limit int) ([]protocol.Event, string, error) {
	var events []protocol.Event
	last := c.cursor
	if c.emitCurrent {
		entry, err := c.reader.Current()
		if err != nil {
			return nil, last, err
		}
		events = append(events, c.event(entry))
		last = entry.Cursor
		c.emitCurrent = false
	}
	for len(events) < limit {
		ok, err := c.reader.Next()
		if err != nil {
			return events, last, err
		}
		if !ok {
			break
		}
		entry, err := c.reader.Current()
		if err != nil {
			return events, last, err
		}
		events = append(events, c.event(entry))
		last = entry.Cursor
	}
	if last != "" {
		c.cursor = last
	}
	return events, last, nil
}

func (c *Collector) event(entry Entry) protocol.Event {
	raw, changed := c.redactor.Apply(entry.Message)
	service := "journal"
	if entry.Transport == "kernel" {
		service = "kernel"
	} else if entry.Unit != "" {
		service = entry.Unit
	}
	observed := time.Now().UTC()
	sourceTime := entry.Realtime.UTC()
	if sourceTime.IsZero() {
		sourceTime = observed
	}
	boot := entry.BootID
	if boot == "" {
		boot = c.bootID
	}
	return protocol.Event{
		EventID:          protocol.EventID(c.agentID, c.sourceID, 1, entry.Cursor, raw),
		SchemaVersion:    protocol.SchemaVersion,
		AgentID:          c.agentID,
		SourceID:         c.sourceID,
		SourceGeneration: 1,
		Hostname:         c.hostname,
		BootID:           boot,
		Service:          service,
		SourceType:       "journal",
		Timestamp:        sourceTime,
		ObservedAt:       observed,
		Severity:         entry.Priority,
		Message:          raw,
		RawMessage:       raw,
		JournalCursor:    entry.Cursor,
		ParserHint:       "journal",
		RedactionApplied: changed,
		Labels: map[string]string{
			"transport": entry.Transport,
		},
	}
}
