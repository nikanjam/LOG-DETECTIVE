package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Agent      AgentConfig      `yaml:"agent"`
	Collection CollectionConfig `yaml:"collection"`
	Buffer     BufferConfig     `yaml:"buffer"`
	Sender     SenderConfig     `yaml:"sender"`
	Health     HealthConfig     `yaml:"health"`
}

type AgentConfig struct {
	DataDir   string `yaml:"data_dir"`
	ConfigDir string `yaml:"config_dir"`
	LogLevel  string `yaml:"log_level"`
	Hostname  string `yaml:"hostname"`
}

type CollectionConfig struct {
	DiscoveryInterval    time.Duration `yaml:"discovery_interval"`
	ReconcileInterval    time.Duration `yaml:"reconcile_interval"`
	MaxConcurrentSources int           `yaml:"max_concurrent_sources"`
	MaxOpenFiles         int           `yaml:"max_open_files"`
	MaxRecordBytes       int           `yaml:"max_record_bytes"`
	ReadBufferBytes      int           `yaml:"read_buffer_bytes"`
	MaxReadBytesPerCycle int           `yaml:"max_read_bytes_per_cycle"`
	TailFromEndMinBytes  int64         `yaml:"tail_from_end_min_bytes"`
	AllowRoots           []string      `yaml:"allow_roots"`
	ManualPaths          []string      `yaml:"manual_paths"`
	NginxConfig          string        `yaml:"nginx_config"`
	JournalEnabled       bool          `yaml:"journal_enabled"`
}

type BufferConfig struct {
	MaxSizeBytes     int64         `yaml:"max_size_bytes"`
	WarnSizeBytes    int64         `yaml:"warn_size_bytes"`
	MinFreeDiskBytes uint64        `yaml:"min_free_disk_bytes"`
	SegmentMaxBytes  int64         `yaml:"segment_max_bytes"`
	FsyncInterval    time.Duration `yaml:"fsync_interval"`
	DeliveredGrace   time.Duration `yaml:"delivered_grace"`
}

type SenderConfig struct {
	Endpoint           string        `yaml:"endpoint"`
	BatchSize          int           `yaml:"batch_size"`
	BatchMaxBytes      int           `yaml:"batch_max_bytes"`
	FlushInterval      time.Duration `yaml:"flush_interval"`
	Timeout            time.Duration `yaml:"timeout"`
	RetryMaxInterval   time.Duration `yaml:"retry_max_interval"`
	CAFile             string        `yaml:"ca_file"`
	CertFile           string        `yaml:"cert_file"`
	KeyFile            string        `yaml:"key_file"`
	InsecureSkipVerify bool          `yaml:"insecure_skip_verify"`
}

type HealthConfig struct {
	Listen string `yaml:"listen"`
}

func Default() Config {
	return Config{
		Agent: AgentConfig{
			DataDir:   "/var/lib/logdetective",
			ConfigDir: "/etc/logdetective",
			LogLevel:  "info",
		},
		Collection: CollectionConfig{
			DiscoveryInterval:    30 * time.Second,
			ReconcileInterval:    2 * time.Second,
			MaxConcurrentSources: 32,
			MaxOpenFiles:         256,
			MaxRecordBytes:       1 << 20,
			ReadBufferBytes:      64 << 10,
			MaxReadBytesPerCycle: 1 << 20,
			TailFromEndMinBytes:  1 << 20,
			AllowRoots:           []string{"/var/log"},
			NginxConfig:          "/etc/nginx/nginx.conf",
			JournalEnabled:       true,
		},
		Buffer: BufferConfig{
			MaxSizeBytes:     512 << 20,
			WarnSizeBytes:    384 << 20,
			MinFreeDiskBytes: 1 << 30,
			SegmentMaxBytes:  64 << 20,
			FsyncInterval:    500 * time.Millisecond,
			DeliveredGrace:   5 * time.Minute,
		},
		Sender: SenderConfig{
			Endpoint:         "https://127.0.0.1:8443/v1/ingest/batches",
			BatchSize:        500,
			BatchMaxBytes:    4 << 20,
			FlushInterval:    time.Second,
			Timeout:          15 * time.Second,
			RetryMaxInterval: 60 * time.Second,
		},
		Health: HealthConfig{Listen: "127.0.0.1:9108"},
	}
}

func Load(path string) (Config, error) {
	cfg := Default()
	if path == "" {
		return cfg, cfg.Validate()
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config: %w", err)
	}
	dec := yaml.NewDecoder(strings.NewReader(string(raw)))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("parse config: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c Config) Validate() error {
	var errs []string
	if c.Agent.DataDir == "" {
		errs = append(errs, "agent.data_dir is required")
	}
	switch strings.ToLower(c.Agent.LogLevel) {
	case "debug", "info", "warn", "error":
	default:
		errs = append(errs, "agent.log_level must be debug, info, warn, or error")
	}
	if c.Collection.DiscoveryInterval < time.Second {
		errs = append(errs, "collection.discovery_interval must be at least 1s")
	}
	if c.Collection.ReconcileInterval < 200*time.Millisecond {
		errs = append(errs, "collection.reconcile_interval must be at least 200ms")
	}
	if c.Collection.MaxConcurrentSources < 1 {
		errs = append(errs, "collection.max_concurrent_sources must be >= 1")
	}
	if c.Collection.MaxOpenFiles < 8 {
		errs = append(errs, "collection.max_open_files must be >= 8")
	}
	if c.Collection.MaxRecordBytes < 1024 {
		errs = append(errs, "collection.max_record_bytes must be >= 1024")
	}
	if c.Collection.ReadBufferBytes < 4096 {
		errs = append(errs, "collection.read_buffer_bytes must be >= 4096")
	}
	if c.Collection.MaxReadBytesPerCycle < c.Collection.ReadBufferBytes {
		errs = append(errs, "collection.max_read_bytes_per_cycle must be >= read_buffer_bytes")
	}
	if c.Collection.TailFromEndMinBytes < 0 {
		errs = append(errs, "collection.tail_from_end_min_bytes must be >= 0")
	}
	if len(c.Collection.AllowRoots) == 0 {
		errs = append(errs, "collection.allow_roots must contain at least one absolute path")
	}
	for _, root := range c.Collection.AllowRoots {
		if !filepath.IsAbs(root) {
			errs = append(errs, "collection.allow_roots entries must be absolute: "+root)
		}
	}
	for _, p := range c.Collection.ManualPaths {
		if !filepath.IsAbs(p) {
			errs = append(errs, "collection.manual_paths entries must be absolute: "+p)
		}
	}
	if c.Buffer.MaxSizeBytes < 1<<20 {
		errs = append(errs, "buffer.max_size_bytes must be >= 1MiB")
	}
	if c.Buffer.WarnSizeBytes <= 0 || c.Buffer.WarnSizeBytes > c.Buffer.MaxSizeBytes {
		errs = append(errs, "buffer.warn_size_bytes must be > 0 and <= max_size_bytes")
	}
	if c.Buffer.SegmentMaxBytes < 64<<10 || c.Buffer.SegmentMaxBytes > c.Buffer.MaxSizeBytes {
		errs = append(errs, "buffer.segment_max_bytes must be between 64KiB and max_size_bytes")
	}
	if c.Buffer.FsyncInterval < 10*time.Millisecond {
		errs = append(errs, "buffer.fsync_interval must be at least 10ms")
	}
	if c.Buffer.DeliveredGrace < 0 {
		errs = append(errs, "buffer.delivered_grace must be >= 0")
	}
	if c.Sender.Endpoint == "" {
		errs = append(errs, "sender.endpoint is required")
	}
	if !strings.HasPrefix(c.Sender.Endpoint, "https://") {
		errs = append(errs, "sender.endpoint must use https")
	}
	if c.Sender.BatchSize < 1 || c.Sender.BatchSize > 5000 {
		errs = append(errs, "sender.batch_size must be between 1 and 5000")
	}
	if c.Sender.BatchMaxBytes < 1024 {
		errs = append(errs, "sender.batch_max_bytes must be >= 1024")
	}
	if c.Sender.FlushInterval < 50*time.Millisecond {
		errs = append(errs, "sender.flush_interval must be at least 50ms")
	}
	if c.Sender.Timeout < time.Second {
		errs = append(errs, "sender.timeout must be at least 1s")
	}
	if c.Sender.RetryMaxInterval < time.Second {
		errs = append(errs, "sender.retry_max_interval must be at least 1s")
	}
	if (c.Sender.CertFile == "") != (c.Sender.KeyFile == "") {
		errs = append(errs, "sender.cert_file and sender.key_file must be set together")
	}
	if c.Health.Listen == "" {
		errs = append(errs, "health.listen is required")
	}
	if len(errs) > 0 {
		return fmt.Errorf("invalid config: %s", strings.Join(errs, "; "))
	}
	return nil
}
