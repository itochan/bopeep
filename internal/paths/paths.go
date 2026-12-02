// Package paths resolves where bopeep keeps its files.
package paths

import "path/filepath"

// StateDir returns bopeep's state directory: $XDG_STATE_HOME/bopeep, or
// $HOME/.local/state/bopeep when XDG_STATE_HOME is unset.
func StateDir(getenv func(string) string) string {
	if x := getenv("XDG_STATE_HOME"); x != "" {
		return filepath.Join(x, "bopeep")
	}
	return filepath.Join(getenv("HOME"), ".local", "state", "bopeep")
}
