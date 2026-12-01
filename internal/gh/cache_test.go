package gh

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestCacheRoundTrip(t *testing.T) {
	dir := t.TempDir()
	empty, err := LoadCache(dir)
	if err != nil || !reflect.DeepEqual(empty, Snapshot{}) {
		t.Fatalf("missing cache = %+v, %v", empty, err)
	}
	want := Snapshot{
		FetchedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		Queue:     []string{"https://github.com/example/app/pull/7"},
		PRs: map[string]PR{"https://github.com/example/app/pull/7": {
			URL: "https://github.com/example/app/pull/7", Repo: "example/app", Number: 7,
			Title: "t", Author: "alice", State: "OPEN", HeadOID: "h",
			MyReview: &Review{State: "APPROVED", CommitOID: "h"}, RequestedMe: true,
		}},
		Err: "boom",
	}
	if err := SaveCache(dir, want); err != nil {
		t.Fatal(err)
	}
	got, err := LoadCache(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	fi, err := os.Stat(filepath.Join(dir, "cache", "github.json"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("file mode = %v, err %v", fi, err)
	}
}

func TestLoadCacheCorrupt(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "cache"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cache", "github.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadCache(dir); err == nil {
		t.Error("want error for corrupt cache")
	}
}
