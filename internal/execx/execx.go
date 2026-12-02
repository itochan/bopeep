// Package execx abstracts running external commands so callers can fake them in tests.
package execx

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// Runner runs a command and returns its standard output. A non-zero exit
// yields an error that includes the command's stderr.
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

// OS is the Runner that executes real processes.
func OS(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return out, fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}
