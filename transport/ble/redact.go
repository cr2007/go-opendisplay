package ble

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

const anyMAC = `(?i)([0-9a-f]{2}[:_-]){5}[0-9a-f]{2}`

type redacted struct {
	msg string
	err error
}

func (r *redacted) Error() string { return r.msg }
func (r *redacted) Unwrap() error { return r.err }

// Redact gives err with the address and the name of f, and every MAC address,
// shown as "<display>". A name of fewer than 4 characters is kept: it is often a
// common word; a name with invalid UTF-8 is also replaced as raw bytes. The
// result wraps err, so [errors.Is] and [errors.As] still work.
func Redact(err error, f Found) error {
	if err == nil {
		return nil
	}
	orig := err.Error()
	// Step 1: replace the address, also in its key file form with no colons.
	s := orig
	for _, k := range []string{f.Address, strings.ReplaceAll(f.Address, ":", "")} {
		if k != "" {
			s = regexp.MustCompile("(?i)"+regexp.QuoteMeta(string([]rune(k)))).ReplaceAllLiteralString(s, "<display>")
			s = strings.ReplaceAll(s, k, "<display>")
		}
	}
	// Step 2: replace the name as a whole word, then any other MAC address.
	if utf8.RuneCountInString(f.Name) >= 4 {
		re := regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}_])` + regexp.QuoteMeta(string([]rune(f.Name))) + `($|[^\p{L}\p{N}_])`)
		for range 2 {
			s = re.ReplaceAllString(s, "${1}<display>${2}")
		}
		if !utf8.ValidString(f.Name) {
			s = strings.ReplaceAll(s, f.Name, "<display>")
		}
	}
	s = regexp.MustCompile(anyMAC).ReplaceAllLiteralString(s, "<display>")
	if s == orig {
		return err
	}
	return &redacted{s, err}
}
