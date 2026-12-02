package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestRunUsage(t *testing.T) {
	for _, args := range [][]string{{"bopeep"}, {"bopeep", "nope"}, {"bopeep", "hook"}} {
		var stderr bytes.Buffer
		if code := run(args, strings.NewReader(""), &bytes.Buffer{}, &stderr); code != 2 || stderr.Len() == 0 {
			t.Errorf("args=%v code=%d stderr=%q", args, code, stderr.String())
		}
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
