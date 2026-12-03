package herdr_test

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/itochan/bopeep/internal/mux"
	"github.com/itochan/bopeep/internal/mux/herdr"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name) //nolint:gosec // name is a literal fixture name from this file
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// recorder returns a Runner that logs "name arg..." and answers from replies keyed by the first two args.
func recorder(calls *[]string, replies map[string][]byte) func(context.Context, string, ...string) ([]byte, error) {
	return func(_ context.Context, name string, args ...string) ([]byte, error) {
		*calls = append(*calls, name+" "+strings.Join(args, " "))
		key := strings.Join(args[:min(2, len(args))], " ")
		return replies[key], nil
	}
}

func TestPanesMergesTabLabels(t *testing.T) {
	var calls []string
	h := herdr.New(recorder(&calls, map[string][]byte{
		"agent list": fixture(t, "agent_list.json"),
		"tab list":   fixture(t, "tab_list.json"),
	}))
	got, err := h.Panes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []mux.Pane{
		{PaneID: "w1:p1", TabID: "w1:t1", WorkspaceID: "w1", CWD: "/home/alice/src/example/app", ForegroundCWD: "/home/alice/src/example/app/.claude/worktrees/pr-7", TabLabel: "app work", SessionID: "sess-aaa", Status: mux.StatusWorking},
		{PaneID: "w2:p1", TabID: "w2:t1", WorkspaceID: "w2", CWD: "/home/alice/src/example/lib", TabLabel: "lib review", SessionID: "sess-bbb", Status: mux.StatusIdle},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestPanesUnknownStatus(t *testing.T) {
	var calls []string
	h := herdr.New(recorder(&calls, map[string][]byte{
		"agent list": fixture(t, "agent_list_unknown.json"),
		"tab list":   fixture(t, "tab_list.json"),
	}))
	got, err := h.Panes(context.Background())
	if err != nil || len(got) != 1 {
		t.Fatalf("got %+v, %v", got, err)
	}
	if got[0].Status != mux.StatusUnknown {
		t.Fatalf("status = %q", got[0].Status)
	}
}

func TestPanesRunnerError(t *testing.T) {
	h := herdr.New(func(context.Context, string, ...string) ([]byte, error) {
		return nil, errors.New("boom")
	})
	if _, err := h.Panes(context.Background()); err == nil {
		t.Fatal("want error")
	}
}

func TestPanesBadJSON(t *testing.T) {
	var calls []string
	h := herdr.New(recorder(&calls, map[string][]byte{"agent list": []byte("not json")}))
	if _, err := h.Panes(context.Background()); err == nil {
		t.Fatal("want error")
	}
}

func TestFocusArgs(t *testing.T) {
	var calls []string
	h := herdr.New(recorder(&calls, map[string][]byte{"tab focus": nil}))
	if err := h.Focus(context.Background(), mux.Pane{TabID: "w1:t1"}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(calls, []string{"herdr tab focus w1:t1"}) {
		t.Fatalf("calls = %v", calls)
	}
}

func TestCloseArgs(t *testing.T) {
	var calls []string
	h := herdr.New(recorder(&calls, map[string][]byte{"tab close": nil}))
	if err := h.CloseTab(context.Background(), mux.Pane{TabID: "w1:t1"}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(calls, []string{"herdr tab close w1:t1"}) {
		t.Fatalf("calls = %v", calls)
	}
}

func TestReadBottomArgs(t *testing.T) {
	var calls []string
	h := herdr.New(recorder(&calls, map[string][]byte{"pane read": []byte("one\n\x1b[31mtwo\x1b[0m\n")}))
	got, err := h.ReadBottom(context.Background(), mux.Pane{PaneID: "w1:p1"}, 15)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"herdr pane read w1:p1 --source visible --lines 15 --format ansi"}; !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls = %v", calls)
	}
	if want := []string{"one", "\x1b[31mtwo\x1b[0m"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
}

func TestReadBottomStripsCR(t *testing.T) {
	var calls []string
	h := herdr.New(recorder(&calls, map[string][]byte{"pane read": []byte("\u276f hi\r\n\x1b[31mline2\x1b[0m\r\n")}))
	got, err := h.ReadBottom(context.Background(), mux.Pane{PaneID: "w1:p1"}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"\u276f hi", "\x1b[31mline2\x1b[0m"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
}

func TestOpenTab(t *testing.T) {
	var calls []string
	h := herdr.New(recorder(&calls, map[string][]byte{"tab create": fixture(t, "tab_created.json")}))
	got, err := h.Open(context.Background(), mux.OpenSpec{
		WorkspaceID: "w1", CWD: "/src/app", Label: "#42", Command: "claude -w '#42'",
	})
	if err != nil {
		t.Fatal(err)
	}
	wantCalls := []string{
		"herdr tab create --workspace w1 --cwd /src/app --label #42 --focus",
		"herdr pane run w1:p9 claude -w '#42'",
	}
	if !reflect.DeepEqual(calls, wantCalls) {
		t.Errorf("calls = %q, want %q", calls, wantCalls)
	}
	want := mux.Pane{PaneID: "w1:p9", TabID: "w1:t9", WorkspaceID: "w1", CWD: "/src/app"}
	if got != want {
		t.Errorf("pane = %+v, want %+v", got, want)
	}
}

func TestOpenWorkspace(t *testing.T) {
	var calls []string
	h := herdr.New(recorder(&calls, map[string][]byte{"workspace create": fixture(t, "workspace_created.json")}))
	got, err := h.Open(context.Background(), mux.OpenSpec{CWD: "/src/app", Label: "app", Command: "claude -w '#42'"})
	if err != nil {
		t.Fatal(err)
	}
	wantCalls := []string{
		"herdr workspace create --cwd /src/app --label app --focus",
		"herdr pane run w5:p1 claude -w '#42'",
	}
	if !reflect.DeepEqual(calls, wantCalls) {
		t.Errorf("calls = %q, want %q", calls, wantCalls)
	}
	if got.PaneID != "w5:p1" || got.TabID != "w5:t1" || got.WorkspaceID != "w5" {
		t.Errorf("pane = %+v", got)
	}
}

func TestOpenCreateFails(t *testing.T) {
	var calls []string
	h := herdr.New(func(_ context.Context, name string, args ...string) ([]byte, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return nil, errors.New("no such workspace")
	})
	if _, err := h.Open(context.Background(), mux.OpenSpec{WorkspaceID: "w1", CWD: "/src/app", Label: "#42", Command: "x"}); err == nil {
		t.Fatal("Open: want error")
	}
	if len(calls) != 1 {
		t.Errorf("calls = %q, want only the create", calls)
	}
}

func TestOpenWithoutRootPaneFails(t *testing.T) {
	var calls []string
	h := herdr.New(recorder(&calls, map[string][]byte{"tab create": []byte(`{"result":{"type":"tab_created"}}`)}))
	if _, err := h.Open(context.Background(), mux.OpenSpec{WorkspaceID: "w1", CWD: "/src/app", Label: "#42", Command: "x"}); err == nil {
		t.Fatal("Open: want error")
	}
	if len(calls) != 1 {
		t.Errorf("calls = %q, want only the create", calls)
	}
}
