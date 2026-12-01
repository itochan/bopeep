package events

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestAppendAndLoad(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	a1 := Event{
		TS: t0, Event: "SessionStart", SessionID: "s-alice", CWD: "/work/example/app",
		Pane: &PaneRef{Mux: "herdr", PaneID: "p1", TabID: "t1", WorkspaceID: "w1"},
	}
	a2 := Event{TS: t0.Add(2 * time.Second), Event: EventTitle, SessionID: "s-alice", Text: "fix bug"}
	b1 := Event{TS: t0.Add(time.Second), Event: "Stop", SessionID: "s-bob"}

	// Write out of order to verify LoadAll sorts by TS.
	for _, ev := range []Event{a2, b1, a1} {
		if err := Append(dir, ev); err != nil {
			t.Fatalf("Append: %v", err)
		}
	}

	got, err := LoadAll(dir)
	if err != nil {
		t.Fatalf("LoadAll: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("sessions = %d, want 2", len(got))
	}
	if want := []Event{a1, a2}; !reflect.DeepEqual(got["s-alice"], want) {
		t.Errorf("s-alice = %+v, want %+v", got["s-alice"], want)
	}
	if want := []Event{b1}; !reflect.DeepEqual(got["s-bob"], want) {
		t.Errorf("s-bob = %+v, want %+v", got["s-bob"], want)
	}
}

func TestAppendPermissions(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	if err := Append(state, Event{TS: time.Now(), Event: "Stop", SessionID: "s1"}); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]os.FileMode{
		filepath.Join(state, "events"):             0o700,
		filepath.Join(state, "events", "s1.jsonl"): 0o600,
	} {
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := fi.Mode().Perm(); got != want {
			t.Errorf("%s mode = %o, want %o", path, got, want)
		}
	}
}

func TestLoadAllMissingDir(t *testing.T) {
	got, err := LoadAll(filepath.Join(t.TempDir(), "nope"))
	if err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if len(got) != 0 {
		t.Errorf("len = %d, want 0", len(got))
	}
}

func TestLoadAllSkipsBrokenLines(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "events"), 0o700); err != nil {
		t.Fatal(err)
	}
	content := `{"ts":"2026-01-01T00:00:00Z","event":"Stop","session_id":"s1"}` + "\n" +
		`{"ts":` + "\n" +
		"\n"
	if err := os.WriteFile(filepath.Join(dir, "events", "s1.jsonl"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := LoadAll(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got["s1"]) != 1 {
		t.Fatalf("events = %d, want 1", len(got["s1"]))
	}
}

func TestAppendRejectsBadSessionID(t *testing.T) {
	for _, id := range []string{"../x", "", "a/b", ".."} {
		if err := Append(t.TempDir(), Event{TS: time.Now(), Event: "Stop", SessionID: id}); err == nil {
			t.Errorf("Append(%q) = nil, want error", id)
		}
	}
}
