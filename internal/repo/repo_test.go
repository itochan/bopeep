package repo

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestParseRemote(t *testing.T) {
	tests := []struct {
		url  string
		want string
		ok   bool
	}{
		{"https://github.com/example/app.git", "example/app", true},
		{"https://github.com/example/app", "example/app", true},
		{"https://github.com/example/app/", "example/app", true},
		{"git@github.com:example/app.git", "example/app", true},
		{"ssh://git@github.com/example/app.git", "example/app", true},
		{"https://gitlab.com/example/app.git", "", false},
		{"https://github.com/example", "", false},
		{"", "", false},
	}
	for _, tt := range tests {
		got, ok := ParseRemote(tt.url)
		if got != tt.want || ok != tt.ok {
			t.Errorf("ParseRemote(%q) = %q, %v; want %q, %v", tt.url, got, ok, tt.want, tt.ok)
		}
	}
}

func TestWorktreePR(t *testing.T) {
	tests := []struct {
		cwd   string
		clone string
		n     int
		ok    bool
	}{
		{"/src/app/.claude/worktrees/pr-1066", "/src/app", 1066, true},
		{"/src/app/.claude/worktrees/pr-1066/android", "/src/app", 1066, true},
		{"/src/app/.claude/worktrees/pr-12abc", "", 0, false},
		{"/src/app/.claude/worktrees/lucky-kay", "", 0, false},
		{"/src/app/.claude/worktrees/pr-", "", 0, false},
		{"/src/app", "", 0, false},
		{"", "", 0, false},
	}
	for _, tt := range tests {
		clone, n, ok := WorktreePR(tt.cwd)
		if clone != tt.clone || n != tt.n || ok != tt.ok {
			t.Errorf("WorktreePR(%q) = %q, %d, %v; want %q, %d, %v", tt.cwd, clone, n, ok, tt.clone, tt.n, tt.ok)
		}
	}
}

// runner returns out for the expected argv and fails otherwise, counting calls.
func runner(t *testing.T, calls *int, want []string, out string, err error) func(context.Context, string, ...string) ([]byte, error) {
	t.Helper()
	return func(_ context.Context, name string, args ...string) ([]byte, error) {
		*calls++
		got := append([]string{name}, args...)
		if !slices.Equal(got, want) {
			t.Errorf("ran %v, want %v", got, want)
		}
		return []byte(out), err
	}
}

func TestOrigin(t *testing.T) {
	var n int
	want := []string{"git", "-C", "/src/app", "remote", "get-url", "origin"}
	got, err := Origin(context.Background(), runner(t, &n, want, "git@github.com:example/app.git\n", nil), "/src/app")
	if err != nil || got != "example/app" {
		t.Errorf("Origin = %q, %v; want example/app", got, err)
	}
	if _, err := Origin(context.Background(), runner(t, &n, want, "", errors.New("no origin")), "/src/app"); err == nil {
		t.Error("Origin with a failing git: want error")
	}
	if _, err := Origin(context.Background(), runner(t, &n, want, "https://gitlab.com/example/app.git\n", nil), "/src/app"); err == nil {
		t.Error("Origin with a non-GitHub remote: want error")
	}
}

func TestMainClone(t *testing.T) {
	var n int
	want := []string{"git", "-C", "/src/app/.claude/worktrees/pr-1", "rev-parse", "--path-format=absolute", "--git-common-dir"}
	got, err := MainClone(context.Background(), runner(t, &n, want, "/src/app/.git\n", nil), "/src/app/.claude/worktrees/pr-1")
	if err != nil || got != "/src/app" {
		t.Errorf("MainClone = %q, %v; want /src/app", got, err)
	}
}

func TestCacheOriginMemoizes(t *testing.T) {
	var ok, bad int
	c := NewCache(func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if args[1] == "/src/app" {
			ok++
			return []byte("https://github.com/example/app.git\n"), nil
		}
		bad++
		return nil, errors.New("not a git repository")
	})
	for range 2 {
		if got := c.Origin(context.Background(), "/src/app"); got != "example/app" {
			t.Errorf("Origin(/src/app) = %q, want example/app", got)
		}
		if got := c.Origin(context.Background(), "/nope"); got != "" {
			t.Errorf("Origin(/nope) = %q, want empty", got)
		}
	}
	if ok != 1 || bad != 1 {
		t.Errorf("git ran %d and %d times, want 1 and 1", ok, bad)
	}
	if got := NewCache(nil).Origin(context.Background(), "/src/app"); got != "" {
		t.Errorf("nil runner: Origin = %q, want empty", got)
	}
}
