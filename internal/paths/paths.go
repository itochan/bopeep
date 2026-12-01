// Package paths resolves where bopeep keeps its files.
package paths

import (
	"errors"
	"os"
	"os/user"
	"path/filepath"
)

// userHomeDir finds the home directory when $HOME is unusable; tests replace
// it.
var userHomeDir = func() (string, error) {
	if h, err := os.UserHomeDir(); err == nil && h != "" {
		return h, nil
	}
	u, err := user.Current()
	if err != nil {
		return "", err
	}
	return u.HomeDir, nil
}

// StateDir returns bopeep's state directory: $XDG_STATE_HOME/bopeep, or
// ~/.local/state/bopeep. A relative XDG_STATE_HOME is ignored, as the XDG
// spec requires; when $HOME is empty or relative, the home directory comes
// from the user database. It fails rather than return a relative path, which
// would scatter state into whatever directory bopeep runs in.
func StateDir(getenv func(string) string) (string, error) {
	if x := getenv("XDG_STATE_HOME"); filepath.IsAbs(x) {
		return filepath.Join(x, "bopeep"), nil
	}
	home := getenv("HOME")
	if !filepath.IsAbs(home) {
		h, err := userHomeDir()
		if err != nil || !filepath.IsAbs(h) {
			return "", errors.New("bopeep: cannot find the home directory for the state directory")
		}
		home = h
	}
	return filepath.Join(home, ".local", "state", "bopeep"), nil
}
