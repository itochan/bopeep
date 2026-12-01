// Package detect picks the Mux implementation for the current environment.
package detect

import (
	"github.com/itochan/bopeep/internal/execx"
	"github.com/itochan/bopeep/internal/mux"
	"github.com/itochan/bopeep/internal/mux/herdr"
)

// Detect returns the Herdr Mux when HERDR_ENV=1, otherwise a nil interface.
func Detect(getenv func(string) string, run execx.Runner) mux.Mux {
	if getenv("HERDR_ENV") == "1" {
		return herdr.New(run)
	}
	return nil
}
