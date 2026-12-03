// Package herdr implements mux.Mux on top of the herdr CLI.
package herdr

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/itochan/bopeep/internal/execx"
	"github.com/itochan/bopeep/internal/mux"
)

const (
	bin     = "herdr"
	timeout = 2 * time.Second
	// openTimeout bounds each command of Open, which creates a shell.
	openTimeout = 5 * time.Second
)

// Herdr is the mux.Mux for Herdr.
type Herdr struct {
	run execx.Runner
}

var _ mux.Mux = (*Herdr)(nil)

// New returns a Herdr that runs commands through run.
func New(run execx.Runner) *Herdr { return &Herdr{run: run} }

// Name returns "herdr".
func (h *Herdr) Name() string { return "herdr" }

func (h *Herdr) call(ctx context.Context, args ...string) ([]byte, error) {
	return h.callFor(ctx, timeout, args...)
}

func (h *Herdr) callFor(ctx context.Context, d time.Duration, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	out, err := h.run(ctx, bin, args...)
	if err != nil {
		return nil, fmt.Errorf("herdr %s: %w", strings.Join(args[:min(2, len(args))], " "), err)
	}
	return out, nil
}

type agentList struct {
	Result struct {
		Agents []struct {
			PaneID        string `json:"pane_id"`
			TabID         string `json:"tab_id"`
			WorkspaceID   string `json:"workspace_id"`
			CWD           string `json:"cwd"`
			ForegroundCWD string `json:"foreground_cwd"`
			AgentStatus   string `json:"agent_status"`
			AgentSession  struct {
				Value string `json:"value"`
			} `json:"agent_session"`
		} `json:"agents"`
	} `json:"result"`
}

type tabList struct {
	Result struct {
		Tabs []struct {
			TabID string `json:"tab_id"`
			Label string `json:"label"`
		} `json:"tabs"`
	} `json:"result"`
}

// Panes lists agent panes, with tab labels merged in. `herdr tab list` without
// --workspace covers every workspace, so one call resolves all labels.
func (h *Herdr) Panes(ctx context.Context) ([]mux.Pane, error) {
	out, err := h.call(ctx, "agent", "list")
	if err != nil {
		return nil, err
	}
	var agents agentList
	if err := json.Unmarshal(out, &agents); err != nil {
		return nil, fmt.Errorf("herdr agent list: decode: %w", err)
	}
	out, err = h.call(ctx, "tab", "list")
	if err != nil {
		return nil, err
	}
	var tabs tabList
	if err := json.Unmarshal(out, &tabs); err != nil {
		return nil, fmt.Errorf("herdr tab list: decode: %w", err)
	}
	labels := make(map[string]string, len(tabs.Result.Tabs))
	for _, t := range tabs.Result.Tabs {
		labels[t.TabID] = t.Label
	}
	panes := make([]mux.Pane, 0, len(agents.Result.Agents))
	for _, a := range agents.Result.Agents {
		panes = append(panes, mux.Pane{
			PaneID:        a.PaneID,
			TabID:         a.TabID,
			WorkspaceID:   a.WorkspaceID,
			CWD:           a.CWD,
			ForegroundCWD: a.ForegroundCWD,
			TabLabel:      labels[a.TabID],
			SessionID:     a.AgentSession.Value,
			Status:        parseStatus(a.AgentStatus),
		})
	}
	return panes, nil
}

func parseStatus(s string) mux.Status {
	switch st := mux.Status(s); st {
	case mux.StatusIdle, mux.StatusWorking, mux.StatusBlocked, mux.StatusDone:
		return st
	default:
		return mux.StatusUnknown
	}
}

// Focus switches to the pane's tab.
func (h *Herdr) Focus(ctx context.Context, p mux.Pane) error {
	_, err := h.call(ctx, "tab", "focus", p.TabID)
	return err
}

// CloseTab closes the pane's tab.
func (h *Herdr) CloseTab(ctx context.Context, p mux.Pane) error {
	_, err := h.call(ctx, "tab", "close", p.TabID)
	return err
}

// created is the part of `herdr tab create` / `workspace create` output that
// Open reads.
type created struct {
	Result struct {
		RootPane struct {
			PaneID      string `json:"pane_id"`
			TabID       string `json:"tab_id"`
			WorkspaceID string `json:"workspace_id"`
			CWD         string `json:"cwd"`
		} `json:"root_pane"`
	} `json:"result"`
}

// Open creates a tab in s.WorkspaceID, or a workspace when that is empty, and
// runs s.Command in its root pane. Both are focused on creation.
func (h *Herdr) Open(ctx context.Context, s mux.OpenSpec) (mux.Pane, error) {
	args := []string{"tab", "create", "--workspace", s.WorkspaceID}
	if s.WorkspaceID == "" {
		args = []string{"workspace", "create"}
	}
	args = append(args, "--cwd", s.CWD, "--label", s.Label, "--focus")
	out, err := h.callFor(ctx, openTimeout, args...)
	if err != nil {
		return mux.Pane{}, err
	}
	var c created
	if err := json.Unmarshal(out, &c); err != nil {
		return mux.Pane{}, fmt.Errorf("herdr %s %s: decode: %w", args[0], args[1], err)
	}
	rp := c.Result.RootPane
	if rp.PaneID == "" {
		return mux.Pane{}, fmt.Errorf("herdr %s %s: no root pane in the response", args[0], args[1])
	}
	p := mux.Pane{PaneID: rp.PaneID, TabID: rp.TabID, WorkspaceID: rp.WorkspaceID, CWD: rp.CWD}
	if _, err := h.callFor(ctx, openTimeout, "pane", "run", p.PaneID, s.Command); err != nil {
		return p, err
	}
	return p, nil
}

// ReadBottom returns the last visible lines of the pane, ANSI escapes kept.
// `herdr pane read` prints raw text with CRLF line endings; the CRs are stripped.
func (h *Herdr) ReadBottom(ctx context.Context, p mux.Pane, lines int) ([]string, error) {
	out, err := h.call(ctx, "pane", "read", p.PaneID,
		"--source", "visible", "--lines", strconv.Itoa(lines), "--format", "ansi")
	if err != nil {
		return nil, err
	}
	parts := strings.Split(string(out), "\n")
	if n := len(parts); n > 0 && parts[n-1] == "" {
		parts = parts[:n-1]
	}
	for i, l := range parts {
		parts[i] = strings.TrimSuffix(l, "\r")
	}
	return parts, nil
}
