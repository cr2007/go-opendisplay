package main

import (
	"bytes"
	"strings"
	"testing"
	"unicode"

	"github.com/cr2007/go-opendisplay/payload"
	"github.com/cr2007/go-opendisplay/transport/ble"
)

func TestInfoPrintsNoControlBytes(t *testing.T) {
	f := ble.Found{Name: "OD12AB34", Address: "AA:BB:CC:DD:EE:FF"}
	in := buildInfo(f, payload.FirmwareVersion{Major: 3, Minor: 4, SHA: "\x1b[2Jabc\u009b"}, true, fakeConfig())
	var text bytes.Buffer
	printInfo(&text, in)
	if i := strings.IndexFunc(text.String(), func(r rune) bool { return unicode.IsControl(r) && r != '\n' }); i >= 0 {
		t.Errorf("info prints the control character %q from the display at byte %d", text.String()[i], i)
	}
}
