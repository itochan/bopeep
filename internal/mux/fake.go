package mux

import "context"

// Fake is an in-memory Mux for tests. It is not safe for concurrent use.
type Fake struct {
	PanesVal []Pane
	Bottom   map[string][]string // keyed by pane ID
	Calls    []string            // recorded "focus <TabID>" / "close <TabID>"
}

var _ Mux = (*Fake)(nil)

// Name returns "fake".
func (f *Fake) Name() string { return "fake" }

// Panes returns PanesVal.
func (f *Fake) Panes(context.Context) ([]Pane, error) { return f.PanesVal, nil }

// Focus records the call.
func (f *Fake) Focus(_ context.Context, p Pane) error {
	f.Calls = append(f.Calls, "focus "+p.TabID)
	return nil
}

// CloseTab records the call.
func (f *Fake) CloseTab(_ context.Context, p Pane) error {
	f.Calls = append(f.Calls, "close "+p.TabID)
	return nil
}

// ReadBottom returns the canned lines for the pane.
func (f *Fake) ReadBottom(_ context.Context, p Pane, _ int) ([]string, error) {
	return f.Bottom[p.PaneID], nil
}
