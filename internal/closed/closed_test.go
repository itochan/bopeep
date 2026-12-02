package closed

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
	r1 := Record{
		TS: t0, SessionID: "s-alice", CWD: "/work/example/app", Title: "fix bug",
		PRURL: "https://github.com/example/app/pull/7",
	}
	r2 := Record{TS: t0.Add(time.Minute), SessionID: "s-bob", CWD: "/work/example/app", Title: "docs"}

	for _, r := range []Record{r1, r2} {
		if err := Append(dir, r); err != nil {
			t.Fatalf("Append: %v", err)
		}
	}

	got, err := LoadAll(dir)
	if err != nil {
		t.Fatalf("LoadAll: %v", err)
	}
	if want := []Record{r1, r2}; !reflect.DeepEqual(got, want) {
		t.Errorf("LoadAll = %+v, want %+v", got, want)
	}
}

func TestAppendPermissions(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	if err := Append(state, Record{TS: time.Now(), SessionID: "s1"}); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]os.FileMode{
		state:                                0o700,
		filepath.Join(state, "closed.jsonl"): 0o600,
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

func TestLoadAllMissingFile(t *testing.T) {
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
	content := `{"ts":"2026-01-01T00:00:00Z","session_id":"s1","title":"ok"}` + "\n" +
		`{"ts":` + "\n" +
		"\n"
	if err := os.WriteFile(filepath.Join(dir, "closed.jsonl"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := LoadAll(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].SessionID != "s1" {
		t.Fatalf("LoadAll = %+v, want one record for s1", got)
	}
}
