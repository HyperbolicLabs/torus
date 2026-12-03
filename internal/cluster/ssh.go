package cluster

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
)

// sshOpts keep remote commands non-interactive. Host keys and identities come
// from the user's own ssh configuration.
var sshOpts = []string{"-o", "BatchMode=yes", "-o", "ConnectTimeout=10", "-o", "LogLevel=ERROR"}

// Run executes cmd on host and returns its stdout.
func Run(ctx context.Context, host, cmd string) ([]byte, error) {
	args := append(append([]string{}, sshOpts...), host, cmd)
	c := exec.CommandContext(ctx, "ssh", args...)
	var stderr bytes.Buffer
	c.Stderr = &stderr
	out, err := c.Output()
	if err != nil {
		return nil, fmt.Errorf("ssh %s %q: %w: %s", host, cmd, err, bytes.TrimSpace(stderr.Bytes()))
	}
	return out, nil
}

// Copy copies a local file to path on host.
func Copy(ctx context.Context, local, host, path string) error {
	args := append(append([]string{"-q"}, sshOpts...), local, host+":"+path)
	if out, err := exec.CommandContext(ctx, "scp", args...).CombinedOutput(); err != nil {
		return fmt.Errorf("scp to %s: %w: %s", host, err, bytes.TrimSpace(out))
	}
	return nil
}
