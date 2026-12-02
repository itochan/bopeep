package hook

import (
	"encoding/json"
	"fmt"
	"strings"
)

type hookCommand struct {
	Type    string `json:"type"`
	Command string `json:"command"`
}

type hookEntry struct {
	Hooks []hookCommand `json:"hooks"`
}

type permissions struct {
	Allow []string `json:"allow"`
}

type settings struct {
	Hooks       map[string][]hookEntry `json:"hooks"`
	Permissions permissions            `json:"permissions"`
}

// Settings returns the JSON snippet to merge into ~/.claude/settings.json.
// exe is the absolute path of the bopeep binary.
func Settings(exe string) ([]byte, error) {
	s := settings{
		Hooks: make(map[string][]hookEntry, len(Events)),
		Permissions: permissions{Allow: []string{
			"Bash(bopeep title:*)",
			"Bash(bopeep ask:*)",
			"Bash(bopeep wait:*)",
			"Bash(bopeep link:*)",
		}},
	}
	for _, ev := range Events {
		s.Hooks[ev] = []hookEntry{{Hooks: []hookCommand{{Type: "command", Command: shellQuote(exe) + " hook " + ev}}}}
	}
	out, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal settings: %w", err)
	}
	return append(out, '\n'), nil
}

// shellQuote single-quotes s for a POSIX shell unless it only contains
// characters that need no quoting.
func shellQuote(s string) string {
	if s != "" && strings.Trim(s, safeChars) == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

const safeChars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_/.+-"
