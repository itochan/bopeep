package report_test

import (
	"errors"
	"testing"
	"time"

	"github.com/itochan/bopeep/internal/events"
	"github.com/itochan/bopeep/internal/hook"
	"github.com/itochan/bopeep/internal/report"
)

var now = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func getenv(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func paneEvent(session, pane string, ts time.Time) events.Event {
	return events.Event{TS: ts, Event: "Stop", SessionID: session, Pane: &events.PaneRef{Mux: "herdr", PaneID: pane}}
}

func TestResolveSessionEnv(t *testing.T) {
	got, err := report.ResolveSession(getenv(map[string]string{"CLAUDE_CODE_SESSION_ID": "s1"}), nil)
	if err != nil || got != "s1" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestResolveSessionByPane(t *testing.T) {
	t0 := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	all := map[string][]events.Event{
		"s1": {paneEvent("s1", "w1:p1", t0)},
		"s2": {paneEvent("s2", "w1:p1", t0.Add(5*time.Minute))},
		"s3": {paneEvent("s3", "w1:p2", t0.Add(10*time.Minute))},
	}
	got, err := report.ResolveSession(getenv(map[string]string{"HERDR_PANE_ID": "w1:p1"}), all)
	if err != nil || got != "s2" {
		t.Fatalf("got %q, %v", got, err)
	}
	all["s4"] = []events.Event{paneEvent("s4", "%3", t0)}
	got, err = report.ResolveSession(getenv(map[string]string{"TMUX_PANE": "%3"}), all)
	if err != nil || got != "s4" {
		t.Fatalf("tmux: got %q, %v", got, err)
	}
}

func TestResolveSessionNone(t *testing.T) {
	all := map[string][]events.Event{"s1": {paneEvent("s1", "w1:p1", now)}}
	for _, vars := range []map[string]string{{}, {"HERDR_PANE_ID": "w9:p9"}} {
		if _, err := report.ResolveSession(getenv(vars), all); !errors.Is(err, report.ErrNoSession) {
			t.Errorf("vars=%v err=%v", vars, err)
		}
	}
}

func newEnv(t *testing.T, vars map[string]string) hook.Env {
	t.Helper()
	return hook.Env{Getenv: getenv(vars), Now: func() time.Time { return now }, StateDir: t.TempDir()}
}

func loadOnly(t *testing.T, env hook.Env, id string) events.Event {
	t.Helper()
	all, err := events.LoadAll(env.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(all[id]) != 1 {
		t.Fatalf("got %d events for %s", len(all[id]), id)
	}
	return all[id][0]
}

func TestWaitWritesEvent(t *testing.T) {
	env := newEnv(t, map[string]string{"CLAUDE_CODE_SESSION_ID": "s1"})
	if err := report.Wait(env, "alice", "review fix"); err != nil {
		t.Fatal(err)
	}
	ev := loadOnly(t, env, "s1")
	if ev.Event != events.EventWait || ev.On != "alice" || ev.Text != "review fix" || !ev.TS.Equal(now) {
		t.Errorf("unexpected event %+v", ev)
	}
}

func TestTitleAskWriteEvents(t *testing.T) {
	for name, tc := range map[string]struct {
		fn   func(hook.Env, string) error
		want string
	}{
		"title": {report.Title, events.EventTitle},
		"ask":   {report.Ask, events.EventAsk},
	} {
		env := newEnv(t, map[string]string{"CLAUDE_CODE_SESSION_ID": "s1"})
		if err := tc.fn(env, "text here"); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		ev := loadOnly(t, env, "s1")
		if ev.Event != tc.want || ev.Text != "text here" {
			t.Errorf("%s: unexpected event %+v", name, ev)
		}
	}
}

func TestReportWithoutSession(t *testing.T) {
	env := newEnv(t, nil)
	if err := report.Title(env, "x"); !errors.Is(err, report.ErrNoSession) {
		t.Errorf("err=%v", err)
	}
}

func TestLinkValidates(t *testing.T) {
	good := []string{
		"https://github.com/example/app/pull/7",
		"https://github.com/example/app/issues/7",
		"example/app#7",
	}
	for _, ref := range good {
		env := newEnv(t, map[string]string{"CLAUDE_CODE_SESSION_ID": "s1"})
		if err := report.Link(env, ref); err != nil {
			t.Errorf("%q: %v", ref, err)
			continue
		}
		if ev := loadOnly(t, env, "s1"); ev.Event != events.EventLink || ev.Link != ref {
			t.Errorf("%q: unexpected event %+v", ref, ev)
		}
	}
	for _, ref := range []string{"hello", "", "https://example.com/example/app/pull/7", "https://github.com/example/app/pull/x", "example/app#", "example/app"} {
		env := newEnv(t, map[string]string{"CLAUDE_CODE_SESSION_ID": "s1"})
		if err := report.Link(env, ref); err == nil {
			t.Errorf("%q: expected error", ref)
		}
		if all, _ := events.LoadAll(env.StateDir); len(all) != 0 {
			t.Errorf("%q: event written despite error", ref)
		}
	}
}
