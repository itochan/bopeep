package paths

import (
	"errors"
	"testing"
)

func TestStateDir(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		home string // what the user database says; empty means it fails
		want string
	}{
		{"xdg", map[string]string{"XDG_STATE_HOME": "/x", "HOME": "/h"}, "/u", "/x/bopeep"},
		{"home", map[string]string{"HOME": "/h"}, "/u", "/h/.local/state/bopeep"},
		{"relative xdg is ignored", map[string]string{"XDG_STATE_HOME": "state", "HOME": "/h"}, "/u", "/h/.local/state/bopeep"},
		{"empty HOME", map[string]string{}, "/u", "/u/.local/state/bopeep"},
		{"relative HOME", map[string]string{"HOME": "h"}, "/u", "/u/.local/state/bopeep"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stubHome(t, tt.home)
			got, err := StateDir(func(k string) string { return tt.env[k] })
			if err != nil || got != tt.want {
				t.Errorf("StateDir() = %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func TestStateDirWithoutHome(t *testing.T) {
	stubHome(t, "")
	if got, err := StateDir(func(string) string { return "" }); err == nil {
		t.Errorf("StateDir() = %q, nil; want an error rather than a relative path", got)
	}
}

func stubHome(t *testing.T, home string) {
	t.Helper()
	old := userHomeDir
	t.Cleanup(func() { userHomeDir = old })
	userHomeDir = func() (string, error) {
		if home == "" {
			return "", errors.New("no home")
		}
		return home, nil
	}
}
