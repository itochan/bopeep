package detect_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/itochan/bopeep/internal/mux/detect"
)

func env(vals map[string]string) func(string) string {
	return func(k string) string { return vals[k] }
}

// runner records each command and answers with err.
func runner(calls *[]string, err error) func(context.Context, string, ...string) ([]byte, error) {
	return func(_ context.Context, name string, args ...string) ([]byte, error) {
		*calls = append(*calls, name+" "+strings.Join(args, " "))
		return nil, err
	}
}

func TestDetectHerdrEnv(t *testing.T) {
	var calls []string
	m := detect.Detect(context.Background(), env(map[string]string{"HERDR_ENV": "1"}), runner(&calls, nil))
	if m == nil || m.Name() != "herdr" {
		t.Fatalf("got %v", m)
	}
	if len(calls) != 0 {
		t.Errorf("inside Herdr there is nothing to probe, ran %q", calls)
	}
}

func TestDetectHerdrServerOutsideHerdr(t *testing.T) {
	var calls []string
	m := detect.Detect(context.Background(), env(nil), runner(&calls, nil))
	if m == nil || m.Name() != "herdr" {
		t.Fatalf("got %v", m)
	}
	if want := []string{"herdr tab list"}; len(calls) != 1 || calls[0] != want[0] {
		t.Errorf("calls = %q, want %q", calls, want)
	}
}

func TestDetectNone(t *testing.T) {
	var calls []string
	if m := detect.Detect(context.Background(), env(nil), runner(&calls, errors.New("no server"))); m != nil {
		t.Fatalf("want nil interface, got %v", m)
	}
}
