// Package detect picks the Mux implementation for the current environment.
package detect

import (
	"context"
	"time"

	"github.com/itochan/bopeep/internal/execx"
	"github.com/itochan/bopeep/internal/mux"
	"github.com/itochan/bopeep/internal/mux/herdr"
)

const probeTimeout = 2 * time.Second

// Detect returns the Herdr Mux when HERDR_ENV=1 or, outside Herdr, when
// `herdr tab list` reaches a running server. Otherwise it returns a nil
// interface. The herdr CLI finds the default server's socket on its own.
func Detect(ctx context.Context, getenv func(string) string, run execx.Runner) mux.Mux {
	if getenv("HERDR_ENV") == "1" {
		return herdr.New(run)
	}
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	if _, err := run(ctx, "herdr", "tab", "list"); err != nil {
		return nil
	}
	return herdr.New(run)
}
