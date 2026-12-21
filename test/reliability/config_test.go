package reliability

import (
	"fmt"
	"os"
	"testing"

	"github.com/nikanjam/LOG-DETECTIVE/internal/config"
)

func writeConfig(t *testing.T, path string, cfg config.Config) {
	t.Helper()
	body := fmt.Sprintf(`agent:
  data_dir: %s
  log_level: error
collection:
  discovery_interval: %s
  reconcile_interval: %s
  max_concurrent_sources: %d
  max_open_files: 256
  max_record_bytes: %d
  read_buffer_bytes: %d
  max_read_bytes_per_cycle: %d
  tail_from_end_min_bytes: %d
  allow_roots:
    - %s
  manual_paths:
    - %s
  nginx_config: %s
  journal_enabled: false
buffer:
  max_size_bytes: %d
  warn_size_bytes: %d
  min_free_disk_bytes: %d
  segment_max_bytes: 1048576
  fsync_interval: 50ms
  delivered_grace: 0s
sender:
  endpoint: %s
  batch_size: 500
  batch_max_bytes: 4194304
  flush_interval: 100ms
  timeout: 5s
  retry_max_interval: 1s
  ca_file: %s
health:
  listen: 127.0.0.1:0
`, cfg.Agent.DataDir, cfg.Collection.DiscoveryInterval, cfg.Collection.ReconcileInterval,
		cfg.Collection.MaxConcurrentSources, cfg.Collection.MaxRecordBytes, cfg.Collection.ReadBufferBytes,
		cfg.Collection.MaxReadBytesPerCycle, cfg.Collection.TailFromEndMinBytes, cfg.Collection.AllowRoots[0],
		cfg.Collection.ManualPaths[0], cfg.Collection.NginxConfig, cfg.Buffer.MaxSizeBytes, cfg.Buffer.WarnSizeBytes,
		cfg.Buffer.MinFreeDiskBytes, cfg.Sender.Endpoint, cfg.Sender.CAFile)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func loadCrashConfig(path string) (config.Config, error) {
	return config.Load(path)
}
