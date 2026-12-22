package opendisplay

import (
	"testing"

	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/internal/fwtable"
)

// FuzzFakesMatchFirmware checks that the root fake gives the replies and the
// etag of the firmware table for any command sequence. The fake fails the test
// on an opcode that it does not know, so unknown opcodes are left out here.
func FuzzFakesMatchFirmware(f *testing.F) {
	for _, s := range fwtable.Seeds() {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		raw, err := config.Serialize(fwtable.Config(data, true))
		if err != nil {
			t.Fatal(err)
		}
		fw := newFakeFW(t)
		fw.pipe, fw.autoEnd, fw.cfg = true, true, raw
		d := fwtable.Display{Config: raw, W: 800, H: 480, Pipe: true, Faults: true}
		err = fwtable.Run(d, data, func(s fwtable.Step) ([][]byte, bool) {
			if s.Unknown {
				return nil, false
			}
			fw.refreshFails = 0
			if s.Fail {
				fw.refreshFails = 1
			}
			if err := fw.Write(s.Frame, true); err != nil {
				t.Fatal(err)
			}
			var got [][]byte
			for len(fw.notes) > 0 {
				got = append(got, <-fw.notes)
			}
			return got, true
		}, func() []byte { return fw.etag })
		if err != nil {
			t.Fatalf("fakeFW: %v", err)
		}
	})
}
