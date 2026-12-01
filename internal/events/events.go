// Package events stores Claude Code hook events as per-session JSONL files.
package events

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

// Event names for events that Claude reports about itself.
const (
	EventTitle = "bopeep.title"
	EventAsk   = "bopeep.ask"
	EventWait  = "bopeep.wait"
	EventLink  = "bopeep.link"
)

// PaneRef identifies the multiplexer pane a session runs in.
type PaneRef struct {
	Mux         string `json:"mux"`
	PaneID      string `json:"pane_id"`
	TabID       string `json:"tab_id"`
	WorkspaceID string `json:"workspace_id"`
}

// Event is one line of a session's JSONL file.
type Event struct {
	TS               time.Time `json:"ts"`
	Event            string    `json:"event"`
	SessionID        string    `json:"session_id"`
	CWD              string    `json:"cwd,omitempty"`
	TranscriptPath   string    `json:"transcript_path,omitempty"`
	Pane             *PaneRef  `json:"pane,omitempty"`
	NotificationType string    `json:"notification_type,omitempty"`
	Source           string    `json:"source,omitempty"`
	Text             string    `json:"text,omitempty"`
	On               string    `json:"on,omitempty"`
	Link             string    `json:"link,omitempty"`
}

func eventsDir(stateDir string) string { return filepath.Join(stateDir, "events") }

// Append writes ev to events/<session_id>.jsonl under stateDir, creating the
// directory if needed. The file lock is held only for the write.
func Append(stateDir string, ev Event) error {
	if ev.SessionID == "" || ev.SessionID == "." || ev.SessionID == ".." ||
		strings.ContainsAny(ev.SessionID, `/\`) {
		return fmt.Errorf("invalid session id %q", ev.SessionID)
	}
	line, err := json.Marshal(ev)
	if err != nil {
		return fmt.Errorf("marshal event: %w", err)
	}
	line = append(line, '\n')

	dir := eventsDir(stateDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create events dir: %w", err)
	}
	// session_id is validated above to be a single path element.
	f, err := os.OpenFile(filepath.Join(dir, ev.SessionID+".jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // path is stateDir plus a validated session id
	if err != nil {
		return fmt.Errorf("open events file: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return fmt.Errorf("lock events file: %w", err)
	}
	_, werr := f.Write(line)
	// Closing the file releases the flock.
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return fmt.Errorf("write event: %w", werr)
	}
	return nil
}

// LoadAll reads every session's events, keyed by session id, each sorted by
// TS ascending. Malformed lines are skipped. A missing directory yields an
// empty map.
func LoadAll(stateDir string) (map[string][]Event, error) {
	dir := eventsDir(stateDir)
	out := map[string][]Event{}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read events dir: %w", err)
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		evs, err := loadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		if len(evs) == 0 {
			continue
		}
		sort.SliceStable(evs, func(i, j int) bool { return evs[i].TS.Before(evs[j].TS) })
		id := strings.TrimSuffix(name, ".jsonl")
		out[id] = evs
	}
	return out, nil
}

func loadFile(path string) ([]Event, error) {
	data, err := os.ReadFile(path) //nolint:gosec // path is built from a directory listing
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var evs []Event
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(nil, len(data)+1)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var ev Event
		if json.Unmarshal(line, &ev) != nil {
			continue
		}
		evs = append(evs, ev)
	}
	return evs, sc.Err()
}
