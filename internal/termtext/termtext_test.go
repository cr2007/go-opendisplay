package termtext

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

func FuzzCleanLeavesNoTerminalControl(f *testing.F) {
	for _, s := range []string{"OD12AB34", "\x1b]52;c;aGk=\a", "\x1b[2J", "a\u009bb", "\u202Eevil", "x\u2028y", "\xff\xfe", "Café 3"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		// Step 1: Look for a rune that a terminal can act on.
		got := Clean(s)
		bad := strings.IndexFunc(got, func(r rune) bool {
			return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029'
		})
		if bad >= 0 || !utf8.ValidString(got) {
			t.Fatalf("Clean(%q) = %q, which a terminal can act on", s, got)
		}
		// Step 2: Look for a rune that changed but that a terminal only shows.
		out := []rune(got)
		for i, r := range []rune(s) {
			lost := i >= len(out) || out[i] != r && unicode.IsPrint(r) && r != utf8.RuneError
			if lost {
				t.Fatalf("Clean(%q) = %q, want rune %d as it is", s, got, i)
			}
		}
	})
}
