package hook

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/itochan/bopeep/internal/events"
)

var fixedNow = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func newEnv(t *testing.T, vars map[string]string) Env {
	t.Helper()
	return Env{
		Getenv:   func(k string) string { return vars[k] },
		Now:      func() time.Time { return fixedNow },
		StateDir: t.TempDir(),
	}
}

func runHook(t *testing.T, name, stdin string, env Env) (int, string) {
	t.Helper()
	var out bytes.Buffer
	code := Run(name, strings.NewReader(stdin), &out, env)
	return code, out.String()
}

func loadOne(t *testing.T, env Env, id string) []events.Event {
	t.Helper()
	all, err := events.LoadAll(env.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	return all[id]
}

func TestRunWritesEvent(t *testing.T) {
	env := newEnv(t, map[string]string{"HERDR_PANE_ID": "w1:p2", "HERDR_TAB_ID": "w1:t1", "HERDR_WORKSPACE_ID": "w1"})
	in := `{"session_id":"s1","transcript_path":"/home/alice/t.jsonl","cwd":"/home/alice/example/app","hook_event_name":"Stop"}`
	code, out := runHook(t, "Stop", in, env)
	if code != 0 || out != "" {
		t.Fatalf("code=%d out=%q", code, out)
	}
	evs := loadOne(t, env, "s1")
	if len(evs) != 1 {
		t.Fatalf("got %d events", len(evs))
	}
	ev := evs[0]
	if ev.Event != "Stop" || ev.CWD != "/home/alice/example/app" || ev.TranscriptPath != "/home/alice/t.jsonl" || !ev.TS.Equal(fixedNow) {
		t.Errorf("unexpected event %+v", ev)
	}
	want := events.PaneRef{Mux: "herdr", PaneID: "w1:p2", TabID: "w1:t1", WorkspaceID: "w1"}
	if ev.Pane == nil || *ev.Pane != want {
		t.Errorf("pane = %+v, want %+v", ev.Pane, want)
	}
}

func TestRunTmuxPane(t *testing.T) {
	env := newEnv(t, map[string]string{"TMUX_PANE": "%3"})
	runHook(t, "Stop", `{"session_id":"s1"}`, env)
	evs := loadOne(t, env, "s1")
	if len(evs) != 1 {
		t.Fatalf("got %d events", len(evs))
	}
	if evs[0].Pane == nil || *evs[0].Pane != (events.PaneRef{Mux: "tmux", PaneID: "%3"}) {
		t.Errorf("pane = %+v", evs[0].Pane)
	}
}

func TestRunNoPane(t *testing.T) {
	env := newEnv(t, nil)
	runHook(t, "Stop", `{"session_id":"s1"}`, env)
	evs := loadOne(t, env, "s1")
	if len(evs) != 1 || evs[0].Pane != nil {
		t.Errorf("events = %+v", evs)
	}
}

func TestRunNotificationType(t *testing.T) {
	env := newEnv(t, nil)
	runHook(t, "Notification", `{"session_id":"s1","notification_type":"permission_prompt"}`, env)
	evs := loadOne(t, env, "s1")
	if len(evs) != 1 || evs[0].NotificationType != "permission_prompt" {
		t.Errorf("events = %+v", evs)
	}
}

func TestRunSource(t *testing.T) {
	env := newEnv(t, nil)
	runHook(t, "SessionStart", `{"session_id":"s1","source":"resume"}`, env)
	evs := loadOne(t, env, "s1")
	if len(evs) != 1 || evs[0].Source != "resume" {
		t.Errorf("events = %+v", evs)
	}
}

func TestRunOtherEventsPrintNothing(t *testing.T) {
	env := newEnv(t, nil)
	code, out := runHook(t, "UserPromptSubmit", `{"session_id":"s1"}`, env)
	if code != 0 || out != "" {
		t.Errorf("code=%d out=%q", code, out)
	}
}

func TestRunDisabled(t *testing.T) {
	env := newEnv(t, map[string]string{"BOPEEP_DISABLE": "1"})
	code, out := runHook(t, "Stop", `{"session_id":"s1"}`, env)
	if code != 0 || out != "" {
		t.Fatalf("code=%d out=%q", code, out)
	}
	if _, err := os.Stat(filepath.Join(env.StateDir, "events")); err == nil {
		t.Error("events dir was created")
	}
}

func TestRunBrokenInput(t *testing.T) {
	for name, in := range map[string]string{
		"empty":      "",
		"not json":   "not json",
		"no session": `{"cwd":"/x"}`,
	} {
		t.Run(name, func(t *testing.T) {
			env := newEnv(t, nil)
			code, out := runHook(t, "Stop", in, env)
			if code != 0 || out != "" {
				t.Fatalf("code=%d out=%q", code, out)
			}
			all, err := events.LoadAll(env.StateDir)
			if err != nil || len(all) != 0 {
				t.Errorf("all=%v err=%v", all, err)
			}
		})
	}
}

func TestRunUnwritableDir(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions are not enforced for root")
	}
	ro := t.TempDir()
	if err := os.Chmod(ro, 0o500); err != nil { //nolint:gosec // the test needs a read-only directory
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(ro, 0o700) }) //nolint:gosec // restore so TempDir cleanup works
	env := newEnv(t, nil)
	env.StateDir = filepath.Join(ro, "state")
	code, out := runHook(t, "Stop", `{"session_id":"s1"}`, env)
	if code != 0 || out != "" {
		t.Errorf("code=%d out=%q", code, out)
	}
}

func TestRunNoPromptText(t *testing.T) {
	env := newEnv(t, nil)
	runHook(t, "UserPromptSubmit", `{"session_id":"s1","prompt":"secret","tool_input":{"command":"secret"}}`, env)
	data, err := os.ReadFile(filepath.Join(env.StateDir, "events", "s1.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "secret") {
		t.Errorf("stored file leaks prompt: %s", data)
	}
}

func TestRunRecoversPanic(t *testing.T) {
	env := newEnv(t, nil)
	env.Now = func() time.Time { panic("boom") }
	code, _ := runHook(t, "Stop", `{"session_id":"s1"}`, env)
	if code != 0 {
		t.Errorf("code=%d", code)
	}
}

func TestSessionStartGuide(t *testing.T) {
	env := newEnv(t, nil)
	code, out := runHook(t, "SessionStart", `{"session_id":"s1"}`, env)
	if code != 0 {
		t.Fatalf("code=%d", code)
	}
	var got struct {
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("invalid JSON %q: %v", out, err)
	}
	h := got.HookSpecificOutput
	if h.HookEventName != "SessionStart" || !strings.Contains(h.AdditionalContext, "bopeep ask") || !strings.Contains(h.AdditionalContext, "bopeep wait --on") {
		t.Errorf("unexpected output %q", out)
	}
	if !strings.HasSuffix(out, "\n") {
		t.Errorf("missing trailing newline: %q", out)
	}
	if !strings.Contains(h.AdditionalContext, "owner/repo#N means a pull request; for an issue, pass its full URL") {
		t.Errorf("guide does not say that owner/repo#N is a pull request: %q", h.AdditionalContext)
	}
}
