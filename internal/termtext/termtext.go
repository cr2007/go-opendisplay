// Package termtext makes text from a device safe to print on a terminal.
package termtext

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Clean gives s with each control character, bidi control, line or
// paragraph separator and invalid UTF-8 byte replaced by "?".
func Clean(s string) string {
	return strings.Map(func(r rune) rune {
		control := unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)
		separator := r == '\u2028' || r == '\u2029'
		if control || separator || r == utf8.RuneError {
			return '?'
		}
		return r
	}, s)
}
