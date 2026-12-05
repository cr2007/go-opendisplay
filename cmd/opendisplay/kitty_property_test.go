//go:build unix

package main

import (
	"regexp"
	"strings"
	"testing"

	"github.com/Gaurav-Gosain/tuitest"
)

var kittyMark = regexp.MustCompile(`\x1b\[\?1049([hl])|\x1b_G([^;\x1b]*)`)

func kittyLedger(out string) (sent []string, freed map[string]bool) {
	freed = map[string]bool{}
	alt := false
	for _, m := range kittyMark.FindAllStringSubmatch(out, -1) {
		if m[1] != "" {
			alt = m[1] == "h"
			continue
		}
		keys := map[string]string{}
		for kv := range strings.SplitSeq(m[2], ",") {
			k, v, _ := strings.Cut(kv, "=")
			keys[k] = v
		}
		switch {
		case keys["a"] == "T" && keys["i"] != "":
			sent = append(sent, keys["i"])
		case keys["a"] == "d" && keys["d"] == "I" && alt:
			freed[keys["i"]] = true
		}
	}
	return sent, freed
}

func FuzzPreviewKittyFrees(f *testing.F) {
	f.Add([]byte{0, 0, 4, 4})
	f.Add([]byte{2, 1, 4})
	f.Fuzz(func(t *testing.T, keys []byte) {
		if len(keys) > 5 {
			return
		}
		var out lockedBuffer
		term := startPreviewMode(t, "kitty", mono.String(), 120, 36, stripes(t, mono, "s.png"),
			tuitest.WithOutputMirror(&out))
		ready(t, term)
		for _, k := range keys {
			if err := term.SendKeys([]any{tuitest.Right, tuitest.Left, tuitest.Down, tuitest.Up, "c", "z"}[int(k)%6]); err != nil {
				t.Fatal(err)
			}
			ready(t, term)
		}
		quit(t, term)
		sent, freed := kittyLedger(out.String())
		if len(sent) == 0 {
			t.Fatal("no kitty image sent")
		}
		for _, id := range sent {
			if !freed[id] {
				t.Fatalf("keys %v: image %s is never deleted by its id on the alt screen", keys, id)
			}
		}
	})
}
