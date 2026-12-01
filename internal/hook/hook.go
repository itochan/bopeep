// Package hook implements the Claude Code hook entry point.
package hook

import (
	"encoding/json"
	"io"
	"time"

	"github.com/itochan/bopeep/internal/events"
)

// Events lists the Claude Code hook events bopeep subscribes to.
var Events = []string{"SessionStart", "UserPromptSubmit", "PostToolUse", "Notification", "Stop", "SessionEnd"}

// maxInput bounds how much of stdin is read.
const maxInput = 1 << 20

// Env carries the process environment so Run can be tested.
type Env struct {
	Getenv   func(string) string
	Now      func() time.Time
	StateDir string
}

// input holds the only keys read from the hook JSON. Prompt text and tool
// input/output are deliberately not decoded.
type input struct {
	SessionID        string `json:"session_id"`
	TranscriptPath   string `json:"transcript_path"`
	CWD              string `json:"cwd"`
	HookEventName    string `json:"hook_event_name"`
	NotificationType string `json:"notification_type"`
	Source           string `json:"source"`
}

// Run records one hook event and always returns 0 so Claude Code is never
// blocked. Panics are recovered. It makes no network calls.
func Run(eventName string, stdin io.Reader, stdout io.Writer, env Env) (code int) {
	defer func() {
		if recover() != nil {
			code = 0
		}
	}()
	if env.Getenv("BOPEEP_DISABLE") == "1" {
		return 0
	}
	data, err := io.ReadAll(io.LimitReader(stdin, maxInput))
	if err != nil {
		return 0
	}
	var in input
	if json.Unmarshal(data, &in) != nil || in.SessionID == "" {
		return 0
	}
	ev := events.Event{
		TS:               env.Now(),
		Event:            eventName,
		SessionID:        in.SessionID,
		CWD:              in.CWD,
		TranscriptPath:   in.TranscriptPath,
		Pane:             paneFromEnv(env.Getenv),
		NotificationType: in.NotificationType,
		Source:           in.Source,
	}
	if events.Append(env.StateDir, ev) != nil {
		return 0
	}
	if eventName == "SessionStart" {
		if g := Guide(in.SessionID); g != "" {
			_, _ = io.WriteString(stdout, g)
		}
	}
	return 0
}

func paneFromEnv(getenv func(string) string) *events.PaneRef {
	if id := getenv("HERDR_PANE_ID"); id != "" {
		return &events.PaneRef{
			Mux:         "herdr",
			PaneID:      id,
			TabID:       getenv("HERDR_TAB_ID"),
			WorkspaceID: getenv("HERDR_WORKSPACE_ID"),
		}
	}
	if id := getenv("TMUX_PANE"); id != "" {
		return &events.PaneRef{Mux: "tmux", PaneID: id}
	}
	return nil
}

// Guide returns the text printed on SessionStart. It is filled in later.
func Guide(sessionID string) string {
	_ = sessionID
	return ""
}
