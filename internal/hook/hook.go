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
			printGuide(stdout, g)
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

type sessionStartOutput struct {
	HookSpecificOutput struct {
		HookEventName     string `json:"hookEventName"`
		AdditionalContext string `json:"additionalContext"`
	} `json:"hookSpecificOutput"`
}

// printGuide writes the SessionStart additionalContext JSON to w.
func printGuide(w io.Writer, guide string) {
	var out sessionStartOutput
	out.HookSpecificOutput.HookEventName = "SessionStart"
	out.HookSpecificOutput.AdditionalContext = guide
	enc := json.NewEncoder(w) // Encode appends the newline
	enc.SetEscapeHTML(false)
	_ = enc.Encode(out)
}

const guide = `bopeep tracks this session on a board. Report state with these commands (they are allowed without prompts):
- bopeep title "<what this session is doing>"  — once the task is clear, and when it changes.
- bopeep ask "<question>"                       — when you need a decision from the human. Ask in chat as usual too.
- bopeep wait --on <who> "<what>"               — when the next move belongs to someone else (e.g. --on alice "fix review comments").
- bopeep link <PR or issue URL | owner/repo#N>  — when this session is tied to a PR or issue. owner/repo#N means a pull request; for an issue, pass its full URL.
ask and wait are cleared automatically when the human sends the next prompt.`

// Guide returns the text injected into the session on SessionStart.
func Guide(_ string) string {
	return guide
}
