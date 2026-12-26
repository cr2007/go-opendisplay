package opendisplay

import (
	"testing"

	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/internal/fwtable"
)

// FuzzFakesMatchFirmware checks that the root fake gives the replies, the etag
// and the config saves of the firmware table for any command sequence. The fake
// fails the test on an opcode that it does not know, so unknown opcodes are left out here.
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
		saves := 0
		checkSaves := func() {
			if fw.saves != saves {
				t.Fatalf("fakeFW saved the config %d times, the table %d times (R18)", fw.saves, saves)
			}
		}
		err = fwtable.Run(raw, true, data, fw, func(s fwtable.Step) bool {
			checkSaves()
			if s.Saves {
				saves++
			}
			fw.refreshFails = 0
			if s.Fail {
				fw.refreshFails = 1
			}
			return !s.Unknown
		}, func() []byte { return fw.etag })
		if err != nil {
			t.Fatalf("fakeFW: %v", err)
		}
		checkSaves()
	})
}
