package shell

import "testing"

func TestQuote(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"/usr/local/bin/bopeep", "/usr/local/bin/bopeep"},
		{"", "''"},
		{"/Users/alice/my tools/bopeep", "'/Users/alice/my tools/bopeep'"},
		{"bob's", `'bob'\''s'`},
		{"$(rm -rf ~)", "'$(rm -rf ~)'"},
	} {
		if got := Quote(tc.in); got != tc.want {
			t.Errorf("Quote(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
