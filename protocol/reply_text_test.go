package protocol

import (
	"errors"
	"strings"
	"testing"
)

// TestErrorsHoldNoConfigData checks that the error for a late config part, or for a
// key reply, shows no byte of its data: an error text goes to a terminal or a log.
func TestErrorsHoldNoConfigData(t *testing.T) {
	_, _, _, start := ParsePipeStart([]byte{0x00, 0x40, 1, 0, 0xA0, 0xA1, 0xA2, 0xA3, 0xA4})
	_, read := (&ConfigReader{}).Add([]byte{0x00, 0x55, 0xA0, 0xA1, 0xA2, 0xA3, 0xA4})
	for name, err := range map[string]error{"pipe START": start, "config read": read} {
		if err == nil || errors.Is(err, ErrShort) {
			t.Fatalf("%s: error %v, want the wrong reply", name, err)
		}
		if strings.Contains(err.Error(), "a1") {
			t.Errorf("%s: the error shows the data: %v", name, err)
		}
	}
}
