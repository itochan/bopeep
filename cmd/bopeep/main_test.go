package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestRunUsage(t *testing.T) {
	for _, args := range [][]string{{"bopeep"}, {"bopeep", "nope"}} {
		var stderr bytes.Buffer
		if code := run(args, strings.NewReader(""), &bytes.Buffer{}, &stderr); code != 2 || stderr.Len() == 0 {
			t.Errorf("args=%v code=%d stderr=%q", args, code, stderr.String())
		}
	}
}

func TestRunHookWithoutEventIsSilent(t *testing.T) {
	// A hook must never fail Claude Code, even when misconfigured.
	var stdout, stderr bytes.Buffer
	if code := run([]string{"bopeep", "hook"}, strings.NewReader(`{"session_id":"s1"}`), &stdout, &stderr); code != 0 || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Errorf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}

func TestRunHooksPrintsJSON(t *testing.T) {
	var stdout bytes.Buffer
	if code := run([]string{"bopeep", "hooks"}, strings.NewReader(""), &stdout, &bytes.Buffer{}); code != 0 {
		t.Fatalf("code=%d", code)
	}
	if !json.Valid(stdout.Bytes()) {
		t.Errorf("invalid JSON: %s", stdout.String())
	}
}

func TestRunHookWritesEvent(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("BOPEEP_DISABLE", "")
	var stdout bytes.Buffer
	code := run([]string{"bopeep", "hook", "Stop"}, strings.NewReader(`{"session_id":"s1"}`), &stdout, &bytes.Buffer{})
	if code != 0 || stdout.Len() != 0 {
		t.Errorf("code=%d stdout=%q", code, stdout.String())
	}
}

func TestRunReportCommands(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("CLAUDE_CODE_SESSION_ID", "s1")
	ok := [][]string{
		{"bopeep", "title", "fix", "login"},
		{"bopeep", "ask", "which", "db?"},
		{"bopeep", "wait", "--on", "alice", "review", "fix"},
		{"bopeep", "wait", "--on=bob", "ci"},
		{"bopeep", "link", "example/app#7"},
	}
	for _, args := range ok {
		var stderr bytes.Buffer
		if code := run(args, strings.NewReader(""), &bytes.Buffer{}, &stderr); code != 0 {
			t.Errorf("args=%v code=%d stderr=%q", args, code, stderr.String())
		}
	}
	bad := [][]string{
		{"bopeep", "title"},
		{"bopeep", "ask", "  "},
		{"bopeep", "wait", "review"},
		{"bopeep", "wait", "--on", "alice"},
		{"bopeep", "link"},
		{"bopeep", "link", "a", "b"},
		{"bopeep", "link", "hello"},
	}
	for _, args := range bad {
		var stderr bytes.Buffer
		if code := run(args, strings.NewReader(""), &bytes.Buffer{}, &stderr); code != 1 || stderr.Len() == 0 {
			t.Errorf("args=%v code=%d stderr=%q", args, code, stderr.String())
		}
	}
}
