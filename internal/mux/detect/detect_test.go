package detect_test

import (
	"context"
	"testing"

	"github.com/itochan/bopeep/internal/mux/detect"
)

func run(context.Context, string, ...string) ([]byte, error) { return nil, nil }

func TestDetectHerdr(t *testing.T) {
	m := detect.Detect(func(k string) string {
		if k == "HERDR_ENV" {
			return "1"
		}
		return ""
	}, run)
	if m == nil || m.Name() != "herdr" {
		t.Fatalf("got %v", m)
	}
}

func TestDetectNone(t *testing.T) {
	if m := detect.Detect(func(string) string { return "" }, run); m != nil {
		t.Fatalf("want nil interface, got %v", m)
	}
}
