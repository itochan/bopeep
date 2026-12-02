package hook

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"
)

type gotEntry struct {
	Hooks []struct {
		Type    string `json:"type"`
		Command string `json:"command"`
	} `json:"hooks"`
}

func TestSettings(t *testing.T) {
	data, err := Settings("/abs/bopeep")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasSuffix(data, []byte("\n")) {
		t.Error("missing trailing newline")
	}
	var got struct {
		Hooks       map[string][]gotEntry `json:"hooks"`
		Permissions struct {
			Allow []string `json:"allow"`
		} `json:"permissions"`
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if len(Events) != 6 {
		t.Fatalf("Events = %v", Events)
	}
	for _, ev := range Events {
		entries := got.Hooks[ev]
		if len(entries) != 1 || len(entries[0].Hooks) != 1 {
			t.Fatalf("hooks.%s = %+v", ev, entries)
		}
		h := entries[0].Hooks[0]
		if h.Type != "command" || h.Command != "/abs/bopeep hook "+ev {
			t.Errorf("hooks.%s[0].hooks[0] = %+v", ev, h)
		}
	}
	want := []string{"Bash(bopeep title:*)", "Bash(bopeep ask:*)", "Bash(bopeep wait:*)", "Bash(bopeep link:*)"}
	if !reflect.DeepEqual(got.Permissions.Allow, want) {
		t.Errorf("allow = %v", got.Permissions.Allow)
	}
}

func TestSettingsQuotesExecutable(t *testing.T) {
	for exe, want := range map[string]string{
		"/home/alice smith/bin/bopeep": `'/home/alice smith/bin/bopeep' hook Stop`,
		"/home/o'neil/bopeep":          `'/home/o'\''neil/bopeep' hook Stop`,
	} {
		data, err := Settings(exe)
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			Hooks map[string][]gotEntry `json:"hooks"`
		}
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatal(err)
		}
		if c := got.Hooks["Stop"][0].Hooks[0].Command; c != want {
			t.Errorf("exe %q: command = %q, want %q", exe, c, want)
		}
	}
}
