package discovery

import "context"

type HostFacts struct {
	Distribution string
	Systemd      bool
}

type Candidate struct {
	SourceID        string
	SourceType      string
	Service         string
	Path            string
	JournalMatch    string
	DetectionMethod string
	ParserHint      string
	ConfigSource    string
	AccessStatus    string
	Detail          string
}

type Discoverer interface {
	Name() string
	Detect(ctx context.Context, facts HostFacts) ([]Candidate, error)
}
