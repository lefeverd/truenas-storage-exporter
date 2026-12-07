// Package host runs fixed programs of the host: the exporter's container shares the host's PID
// namespace (`pid: host`) and is privileged, so nsenter can enter PID 1's mount namespace and run
// the host's own binaries. Their versions then always match the host (e.g. TrueNAS's smartctl).
package host

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"strings"
	"time"
)

const nsenter = "/usr/bin/nsenter"

// Command is one host program, run as `nsenter -t 1 -m -- <Path> <args>`.
type Command struct {
	// Path is the program's absolute path on the host, e.g. /usr/sbin/smartctl.
	Path string
	// Timeout bounds each run; the program is killed when it expires.
	Timeout time.Duration
	Logger  *slog.Logger
}

// Run runs the program with args and returns its exit status and stdout. err is set only when
// it couldn't run to completion (nsenter missing, timeout); a non-zero exit status is not an
// error, it's for the caller to interpret.
func (c Command) Run(ctx context.Context, args ...string) (int, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()

	argv := append([]string{"-t", "1", "-m", "--", c.Path}, args...)
	// #nosec G204 -- argv is built from fixed programs and arguments, never from input.
	cmd := exec.CommandContext(ctx, nsenter, argv...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.Output()

	if ctx.Err() != nil {
		return -1, stdout, fmt.Errorf("%s %s: %w", c.Path, strings.Join(args, " "), ctx.Err())
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		// nsenter itself failing (e.g. not privileged) also lands here, with nothing on stdout:
		// say why, as the caller only sees the exit status.
		if len(stdout) == 0 && stderr.Len() > 0 {
			c.Logger.Warn("host command failed", "path", c.Path, "args", args,
				"exit_status", exitErr.ExitCode(), "stderr", strings.TrimSpace(stderr.String()))
		}
		return exitErr.ExitCode(), stdout, nil
	}
	if err != nil {
		return -1, stdout, fmt.Errorf("%s %s: %w", c.Path, strings.Join(args, " "), err)
	}
	return 0, stdout, nil
}
