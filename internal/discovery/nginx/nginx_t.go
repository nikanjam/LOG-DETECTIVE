package nginx

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"time"
)

var nginxCandidates = []string{"/usr/sbin/nginx", "/usr/bin/nginx", "/usr/local/nginx/sbin/nginx"}

const (
	nginxTTimeout   = 5 * time.Second
	nginxTMaxOutput = 8 << 20
)

type DumpResult struct {
	Path     string
	Stdout   string
	Stderr   string
	ExitCode int
}

// DumpEffectiveConfig runs a fixed nginx binary with -T. User-controlled shell
// arguments are never interpolated. Failure is reported to the caller; the
// native parser remains the fallback.
func DumpEffectiveConfig(ctx context.Context) (DumpResult, error) {
	bin := ""
	for _, candidate := range nginxCandidates {
		if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
			bin = candidate
			break
		}
	}
	if bin == "" {
		return DumpResult{}, fmt.Errorf("nginx binary not found in fixed paths")
	}
	ctx, cancel := context.WithTimeout(ctx, nginxTTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-T")
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/bin", "LANG=C"}
	var stdout, stderr limitedBuffer
	stdout.limit = nginxTMaxOutput
	stderr.limit = 64 << 10
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	res := DumpResult{Path: bin, Stdout: stdout.String(), Stderr: stderr.String()}
	if cmd.ProcessState != nil {
		res.ExitCode = cmd.ProcessState.ExitCode()
	}
	if stdout.truncated {
		return res, fmt.Errorf("nginx -T output exceeded %d bytes", nginxTMaxOutput)
	}
	if err != nil {
		return res, fmt.Errorf("nginx -T failed: %w", err)
	}
	return res, nil
}

type limitedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if l.buf.Len() >= l.limit {
		l.truncated = true
		return len(p), nil
	}
	remain := l.limit - l.buf.Len()
	if len(p) > remain {
		l.truncated = true
		_, _ = l.buf.Write(p[:remain])
		return len(p), nil
	}
	return l.buf.Write(p)
}

func (l *limitedBuffer) String() string { return l.buf.String() }
