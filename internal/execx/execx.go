// Package execx abstracts running external commands so callers can fake them in tests.
package execx

import (
	"bytes"
	"context"
	"os/exec"
	"strings"
)

// Runner runs a command and returns its standard output. A non-zero exit
// yields an error that includes the command's stderr.
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

// ExitError is a command that failed, with what it wrote to stderr.
type ExitError struct {
	Name   string
	Err    error
	Stderr string // trimmed
}

func (e *ExitError) Error() string { return e.Name + ": " + e.Err.Error() + ": " + e.Stderr }

func (e *ExitError) Unwrap() error { return e.Err }

// OS is the Runner that executes real processes. Failures are *ExitError.
func OS(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return out, &ExitError{Name: name, Err: err, Stderr: strings.TrimSpace(stderr.String())}
	}
	return out, nil
}
