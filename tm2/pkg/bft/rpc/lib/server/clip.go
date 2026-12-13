package rpcserver

import "fmt"

// maxLoggedTextBytes bounds the caller's text one log field keeps, in bytes.
const maxLoggedTextBytes = 128

// ClipForLog returns the first 128 bytes of s, followed by "...(<n> bytes)"
// when s is longer, so text a caller sent, or an app answered, stays short in
// the node log and reads as cut. Each byte outside printable ASCII, each quote
// and each backslash becomes '?', so a log handler escapes none of the kept
// bytes and a cut mid-character leaves no invalid UTF-8.
func ClipForLog[T string | []byte](s T) string {
	// A copy, so the caller's bytes stay as they were.
	clipped := append([]byte(nil), s[:min(len(s), maxLoggedTextBytes)]...)
	for i, c := range clipped {
		if c < ' ' || c > '~' || c == '"' || c == '\\' {
			clipped[i] = '?'
		}
	}
	if len(s) > maxLoggedTextBytes {
		return fmt.Sprintf("%s...(%d bytes)", clipped, len(s))
	}
	return string(clipped)
}
