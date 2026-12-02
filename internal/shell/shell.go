// Package shell builds text for a POSIX shell.
package shell

import "strings"

const safeChars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_/.+-"

// Quote single-quotes s for a POSIX shell unless it only contains characters
// that need no quoting.
func Quote(s string) string {
	if s != "" && strings.Trim(s, safeChars) == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
