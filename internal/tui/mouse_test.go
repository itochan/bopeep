package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/itochan/bopeep/internal/mux"
)

// lineIndex is the screen line of out that first contains sub.
func lineIndex(t *testing.T, out, sub string) int {
	t.Helper()
	for y, l := range strings.Split(out, "\n") {
		if strings.Contains(l, sub) {
			return y
		}
	}
	t.Fatalf("no line contains %q:\n%s", sub, out)
	return -1
}

// clickOn left-clicks the first screen line that contains sub.
func clickOn(t *testing.T, m tea.Model, sub string) tea.Model {
	t.Helper()
	return send(t, m, tea.MouseClickMsg{X: 3, Y: lineIndex(t, render(m), sub), Button: tea.MouseLeft})
}

func sixPanes() *mux.Fake {
	fake := &mux.Fake{}
	for _, sid := range []string{"s1", "s2", "s3", "s4", "s5", "s6"} {
		fake.PanesVal = append(fake.PanesVal, testPane(sid, mux.StatusIdle, "title-"+sid))
	}
	return fake
}

func sixPaneModel(t *testing.T, height int) tea.Model {
	t.Helper()
	fake := sixPanes()
	return send(t, New(testDeps(t, fake)),
		tea.WindowSizeMsg{Width: 80, Height: height},
		panesMsg{panes: fake.PanesVal},
	)
}

func selectedTitle(m tea.Model) string { return m.(model).selected().Title }

func TestViewEnablesMouse(t *testing.T) {
	if got := New(testDeps(t, nil)).View().MouseMode; got != tea.MouseModeCellMotion {
		t.Errorf("MouseMode = %v, want cell motion", got)
	}
}

func TestFooterShowsMouseHelp(t *testing.T) {
	d := testDeps(t, nil)
	d.Now = fixedNow(t0.Add(2 * time.Minute))
	m := send(t, New(d), tea.WindowSizeMsg{Width: 80, Height: 20}, cacheMsg{snap: snapshot(t0, nil)})
	gh := lineWith(t, render(m), "gh: ok (2m ago)")
	if !strings.HasSuffix(gh, "click select  wheel move") || lipgloss.Width(gh) != 80 {
		t.Errorf("gh status line does not end with the mouse help at the right edge: %q", gh)
	}

	// Without room for it, the gh status keeps the line to itself.
	m = send(t, m, tea.WindowSizeMsg{Width: 30, Height: 20})
	if gh := lineWith(t, render(m), "gh: ok"); strings.Contains(gh, "click") {
		t.Errorf("mouse help squeezed into a narrow terminal: %q", gh)
	}
}

func TestClickSelectsRow(t *testing.T) {
	m := sixPaneModel(t, 20)
	for _, title := range []string{"title-s4", "title-s2"} {
		m = clickOn(t, m, title)
		if got := selectedTitle(m); got != title {
			t.Errorf("selected %q after clicking %s", got, title)
		}
	}
}

func TestClickOutsideRowsKeepsSelection(t *testing.T) {
	m := clickOn(t, sixPaneModel(t, 20), "title-s3")
	for _, sub := range []string{"(6)", "gh: ", "q quit"} {
		m = clickOn(t, m, sub)
		if got := selectedTitle(m); got != "title-s3" {
			t.Errorf("clicking %q moved the selection to %q", sub, got)
		}
	}
	// Below the last line, above the first, and with another button.
	for _, c := range []tea.MouseClickMsg{
		{X: 3, Y: 19, Button: tea.MouseLeft},
		{X: 3, Y: -1, Button: tea.MouseLeft},
		{X: 3, Y: lineIndex(t, render(m), "title-s1"), Button: tea.MouseRight},
	} {
		m = send(t, m, c)
		if got := selectedTitle(m); got != "title-s3" {
			t.Errorf("%v moved the selection to %q", c, got)
		}
	}
}

func TestClickWhenScrolled(t *testing.T) {
	m := sixPaneModel(t, 7)
	for range 5 {
		m = send(t, m, keyPress("j"))
	}
	if out := render(m); strings.Contains(out, "title-s1") {
		t.Fatalf("view did not scroll:\n%s", out)
	}
	m = clickOn(t, m, "title-s5")
	if got := selectedTitle(m); got != "title-s5" {
		t.Errorf("selected %q after clicking title-s5 in a scrolled view", got)
	}
}

func TestClickSelectsGroupHeaderWithoutFolding(t *testing.T) {
	m := send(t, New(testDeps(t, nil)),
		tea.WindowSizeMsg{Width: 100, Height: 20},
		cacheMsg{snap: snapshot(t0, []string{lib7URL, pr42URL}, lib7(), queuedPR(42))},
	)
	m, cmd := m.Update(tea.MouseClickMsg{X: 3, Y: lineIndex(t, render(m), "example/app"), Button: tea.MouseLeft})
	if cmd != nil {
		t.Error("clicking a header returned a command")
	}
	if !strings.Contains(selectedLine(m), "example/app") {
		t.Errorf("header not selected: %q", selectedLine(m))
	}
	if out := render(m); !strings.Contains(out, "▾ example/app (1)") {
		t.Errorf("clicking the header folded it:\n%s", out)
	}
}

func TestClickIgnoredWhileAsking(t *testing.T) {
	m := sixPaneModel(t, 20)
	y := lineIndex(t, render(m), "title-s3")
	mm := m.(model)
	mm.remove = &removeAsk{path: "/work/wt"}
	m = send(t, mm, tea.MouseClickMsg{X: 3, Y: y, Button: tea.MouseLeft})
	if m.(model).remove == nil {
		t.Error("a click answered the question")
	}
	if got := selectedTitle(m); got != "title-s1" {
		t.Errorf("a click behind the question selected %q", got)
	}
}

func TestWheelMovesSelection(t *testing.T) {
	m := sixPaneModel(t, 20)
	first := selectedTitle(m)
	m = send(t, m, tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	if selectedTitle(m) == first {
		t.Error("wheel down did not move the selection")
	}
	m = send(t, m, tea.MouseWheelMsg{Button: tea.MouseWheelUp}, tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	if got := selectedTitle(m); got != first {
		t.Errorf("wheel up did not move back to the top: %q", got)
	}
}
