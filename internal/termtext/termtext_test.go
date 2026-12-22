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
		got := Clean(s)
		bad := strings.IndexFunc(got, func(r rune) bool {
			return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029'
		})
		if bad >= 0 || !utf8.ValidString(got) {
			t.Fatalf("Clean(%q) = %q, which a terminal can act on", s, got)
		}
		nothingToReplace := utf8.ValidString(s) && strings.IndexFunc(s, func(r rune) bool { return Clean(string(r)) != string(r) }) < 0
		if nothingToReplace && got != s {
			t.Fatalf("Clean(%q) = %q, want the text as it is", s, got)
		}
	})
}
