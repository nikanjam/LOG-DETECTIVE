package protocol

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"
)

const SchemaVersion = 1

// Event is the agent-side log record persisted before delivery.
// Backend-owned fields such as tenant_id and received_at are not assigned here.
type Event struct {
	EventID          string            `json:"event_id"`
	SchemaVersion    int               `json:"schema_version"`
	AgentID          string            `json:"agent_id"`
	SourceID         string            `json:"source_id"`
	SourceGeneration int64             `json:"source_generation"`
	Sequence         uint64            `json:"sequence,omitempty"`
	Hostname         string            `json:"hostname"`
	BootID           string            `json:"boot_id"`
	Service          string            `json:"service"`
	SourceType       string            `json:"source_type"`
	Timestamp        time.Time         `json:"timestamp,omitempty"`
	ObservedAt       time.Time         `json:"observed_at"`
	Severity         string            `json:"severity,omitempty"`
	Message          string            `json:"message"`
	RawMessage       string            `json:"raw_message"`
	FilePath         string            `json:"file_path,omitempty"`
	FileDevice       uint64            `json:"file_device,omitempty"`
	FileInode        uint64            `json:"file_inode,omitempty"`
	FileOffset       int64             `json:"file_offset,omitempty"`
	FileEndOffset    int64             `json:"file_end_offset,omitempty"`
	JournalCursor    string            `json:"journal_cursor,omitempty"`
	ParserHint       string            `json:"parser_hint,omitempty"`
	RedactionApplied bool              `json:"redaction_applied"`
	Truncated        bool              `json:"truncated,omitempty"`
	Operational      bool              `json:"operational,omitempty"`
	Labels           map[string]string `json:"labels,omitempty"`
}

type Batch struct {
	BatchID         string    `json:"batch_id"`
	ProtocolVersion string    `json:"protocol_version"`
	AgentVersion    string    `json:"agent_version"`
	SchemaVersion   int       `json:"schema_version"`
	AgentID         string    `json:"agent_id"`
	CreatedAt       time.Time `json:"created_at"`
	Events          []Event   `json:"events"`
}

type Ack struct {
	BatchID    string    `json:"batch_id"`
	Status     string    `json:"status"`
	AcceptedAt time.Time `json:"accepted_at"`
}

type ErrorBody struct {
	Error struct {
		Code      string `json:"code"`
		Message   string `json:"message"`
		Retryable bool   `json:"retryable"`
	} `json:"error"`
}

// EventID is deterministic for a reread of the same source record.
// rawMessage must be the same bytes that are persisted after redaction.
func EventID(agentID, sourceID string, generation int64, identityPosition, rawMessage string) string {
	sum := sha256.Sum256([]byte(rawMessage))
	material := fmt.Sprintf("%s\n%s\n%d\n%s\n%s", agentID, sourceID, generation, identityPosition, hex.EncodeToString(sum[:]))
	id := sha256.Sum256([]byte(material))
	return hex.EncodeToString(id[:])
}

func SourceID(kind, canonical string) string {
	sum := sha256.Sum256([]byte(kind + "\n" + canonical))
	return "src_" + hex.EncodeToString(sum[:16])
}
