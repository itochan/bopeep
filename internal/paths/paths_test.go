package paths

import "testing"

func TestStateDir(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"xdg", map[string]string{"XDG_STATE_HOME": "/x"}, "/x/bopeep"},
		{"home", map[string]string{"HOME": "/h"}, "/h/.local/state/bopeep"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := StateDir(func(k string) string { return tt.env[k] })
			if got != tt.want {
				t.Errorf("StateDir() = %q, want %q", got, tt.want)
			}
		})
	}
}
