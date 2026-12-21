package nginx

import (
	"context"
	"os"
	"path/filepath"

	"github.com/nikanjam/LOG-DETECTIVE/internal/discovery"
	"github.com/nikanjam/LOG-DETECTIVE/internal/paths"
	"github.com/nikanjam/LOG-DETECTIVE/internal/protocol"
)

type Discoverer struct {
	ConfigPath string
	AllowRoots []string
}

func (d Discoverer) Name() string { return "nginx" }

func (d Discoverer) Detect(ctx context.Context, facts discovery.HostFacts) ([]discovery.Candidate, error) {
	configPath := d.ConfigPath
	if configPath == "" {
		configPath = "/etc/nginx/nginx.conf"
	}
	if _, err := os.Stat(configPath); err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return []discovery.Candidate{{
			SourceType: "file", Service: "nginx", DetectionMethod: "config",
			ConfigSource: configPath, AccessStatus: accessStatus(err), Detail: err.Error(),
		}}, err
	}
	var refs []LogRef
	if dump, dumpErr := DumpEffectiveConfig(ctx); dumpErr == nil {
		parsed, parseErr := ParseBytes(dump.Stdout, dump.Path+" -T", filepath.Dir(configPath))
		if parseErr == nil {
			refs = parsed
		}
	}
	if refs == nil {
		parsed, err := ParseFile(configPath)
		if err != nil {
			return []discovery.Candidate{{
				SourceType: "file", Service: "nginx", DetectionMethod: "config",
				ConfigSource: configPath, AccessStatus: accessStatus(err), Detail: err.Error(),
			}}, err
		}
		refs = parsed
	}
	seen := map[string]bool{}
	var out []discovery.Candidate
	for _, ref := range refs {
		if ref.Unsupported != "" || ref.Path == "" {
			out = append(out, discovery.Candidate{
				SourceType: "file", Service: "nginx", Path: ref.Path, DetectionMethod: "config",
				ParserHint: ref.Kind, ConfigSource: ref.ConfigSource, AccessStatus: "unsupported", Detail: ref.Unsupported,
			})
			continue
		}
		if seen[ref.Path] {
			continue
		}
		seen[ref.Path] = true
		resolved, allowErr := paths.ResolveAllowed(ref.Path, d.allowRoots(ref.Path))
		status := "readable"
		detail := ""
		if allowErr != nil {
			status = "denied"
			detail = allowErr.Error()
			resolved = ref.Path
		} else if _, err := os.Stat(resolved); err != nil {
			status = accessStatus(err)
			detail = err.Error()
		}
		parser := "nginx_access"
		if ref.Kind == "error_log" {
			parser = "nginx_error"
		}
		out = append(out, discovery.Candidate{
			SourceID:        protocol.SourceID("file", resolved),
			SourceType:      "file",
			Service:         "nginx",
			Path:            resolved,
			DetectionMethod: "config",
			ParserHint:      parser,
			ConfigSource:    ref.ConfigSource,
			AccessStatus:    status,
			Detail:          detail,
		})
	}
	return out, nil
}

func (d Discoverer) allowRoots(path string) []string {
	roots := append([]string{}, d.AllowRoots...)
	roots = append(roots, filepath.Dir(path))
	return roots
}

func accessStatus(err error) string {
	if os.IsPermission(err) {
		return "denied"
	}
	if os.IsNotExist(err) {
		return "not_found"
	}
	return "error"
}
