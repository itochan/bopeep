// Package mux abstracts the terminal multiplexer that hosts Claude Code panes.
package mux

import "context"

// Status is the activity state of the agent in a pane.
type Status string

// Known statuses. Anything a multiplexer reports outside these becomes StatusUnknown.
const (
	StatusIdle    Status = "idle"
	StatusWorking Status = "working"
	StatusBlocked Status = "blocked"
	StatusDone    Status = "done"
	StatusUnknown Status = "unknown"
)

// Pane is one agent pane as seen by the multiplexer.
type Pane struct {
	PaneID      string
	TabID       string
	WorkspaceID string
	CWD         string
	// ForegroundCWD is the working directory of the pane's foreground process
	// (the agent), which can differ from CWD, the shell's; "" when unknown.
	ForegroundCWD string
	TabLabel      string
	SessionID     string
	Status        Status
}

// OpenSpec describes a tab to open with Open.
type OpenSpec struct {
	WorkspaceID string // empty: create a new workspace at CWD
	CWD         string
	Label       string // the tab's label, or the new workspace's
	Command     string // run in the new tab's pane
}

// Mux is the operations bopeep needs from a terminal multiplexer.
type Mux interface {
	Name() string
	Panes(ctx context.Context) ([]Pane, error)
	Focus(ctx context.Context, p Pane) error
	// ReadBottom returns the last visible lines of the pane, ANSI escapes included.
	ReadBottom(ctx context.Context, p Pane, lines int) ([]string, error)
	CloseTab(ctx context.Context, p Pane) error
	// Open creates a tab (or a workspace when s.WorkspaceID is empty), runs
	// s.Command in its pane, focuses it and returns that pane.
	Open(ctx context.Context, s OpenSpec) (Pane, error)
}
