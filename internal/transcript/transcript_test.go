package transcript

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReadAllFields(t *testing.T) {
	got, err := NewReader().Read("testdata/all.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if got.CustomTitle != "My custom title" || got.AITitle != "Generated title" || got.LastPrompt != "fix the bug" {
		t.Errorf("unexpected info: %+v", got)
	}
	want := PRRef{Repo: "example/app", Number: 123, URL: "https://github.com/example/app/pull/123"}
	if len(got.PRs) != 1 || got.PRs[0] != want {
		t.Errorf("PRs = %+v, want [%+v]", got.PRs, want)
	}
}

func TestReadLastWins(t *testing.T) {
	p := filepath.Join(t.TempDir(), "t.jsonl")
	body := `{"type":"ai-title","aiTitle":"first"}` + "\n" + `{"type":"ai-title","aiTitle":"second"}` + "\n"
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := NewReader().Read(p)
	if err != nil {
		t.Fatal(err)
	}
	if got.AITitle != "second" {
		t.Errorf("AITitle = %q, want second", got.AITitle)
	}
}

func TestReadPRsDedup(t *testing.T) {
	got, err := NewReader().Read("testdata/prs.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.PRs) != 2 {
		t.Fatalf("len(PRs) = %d, want 2: %+v", len(got.PRs), got.PRs)
	}
	if got.PRs[0].Number != 1 || got.PRs[1].Number != 2 {
		t.Errorf("order wrong: %+v", got.PRs)
	}
}

func TestReadMissing(t *testing.T) {
	got, err := NewReader().Read(filepath.Join(t.TempDir(), "nope.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if got.CustomTitle != "" || got.AITitle != "" || got.LastPrompt != "" || got.PRs != nil {
		t.Errorf("want empty Info, got %+v", got)
	}
}

func TestReadCached(t *testing.T) {
	p := filepath.Join(t.TempDir(), "t.jsonl")
	if err := os.WriteFile(p, []byte(`{"type":"ai-title","aiTitle":"AAAA"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	r := NewReader()
	first, err := r.Read(p)
	if err != nil || first.AITitle != "AAAA" {
		t.Fatalf("first read: %+v, %v", first, err)
	}
	if err := os.WriteFile(p, []byte(`{"type":"ai-title","aiTitle":"BBBB"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
	second, err := r.Read(p)
	if err != nil || second.AITitle != "AAAA" {
		t.Errorf("want cached AAAA, got %+v, %v", second, err)
	}
	// A different mtime invalidates the cache.
	later := st.ModTime().Add(time.Hour)
	if err := os.Chtimes(p, later, later); err != nil {
		t.Fatal(err)
	}
	third, err := r.Read(p)
	if err != nil || third.AITitle != "BBBB" {
		t.Errorf("want fresh BBBB, got %+v, %v", third, err)
	}
}

func TestReadHugeLine(t *testing.T) {
	p := filepath.Join(t.TempDir(), "t.jsonl")
	f, err := os.Create(p) //nolint:gosec // path is inside t.TempDir()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"type":"user","message":"` + strings.Repeat("x", 20<<20) + `"}` + "\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"type":"ai-title","aiTitle":"after huge"}` + "\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := NewReader().Read(p)
	if err != nil {
		t.Fatal(err)
	}
	if got.AITitle != "after huge" {
		t.Errorf("AITitle = %q", got.AITitle)
	}
}

func TestReadNoTrailingNewline(t *testing.T) {
	p := filepath.Join(t.TempDir(), "t.jsonl")
	if err := os.WriteFile(p, []byte(`{"type":"last-prompt","lastPrompt":"hi"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := NewReader().Read(p)
	if err != nil || got.LastPrompt != "hi" {
		t.Errorf("got %+v, %v", got, err)
	}
}
