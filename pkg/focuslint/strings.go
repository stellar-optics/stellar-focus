package focuslint

import "strconv"

// unquote decodes a Go string literal's source text (still carrying its
// quotes and escapes) into its value.
func unquote(raw string) (string, bool) {
	v, err := strconv.Unquote(raw)
	if err != nil {
		return "", false
	}
	return v, true
}

// shorten abbreviates a seed-shaped string in a diagnostic, so a real secret
// is never printed in full even in the analyzer's own warning.
func shorten(s string) string {
	if len(s) <= 8 {
		return s
	}
	return s[:4] + "…" + s[len(s)-4:]
}
