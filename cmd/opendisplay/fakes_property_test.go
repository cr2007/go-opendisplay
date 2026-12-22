package main

import (
	"testing"

	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/internal/fwtable"
	"github.com/cr2007/go-opendisplay/opendisplaytest"
)

// FuzzFakesMatchFirmware checks that opendisplaytest and fakeDisplay give the
// replies and the etag of the firmware table for any command sequence.
// fakeDisplay has no pipe, no refresh fault and no panel size.
func FuzzFakesMatchFirmware(f *testing.F) {
	for _, s := range fwtable.Seeds() {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		// Step 1: Check opendisplaytest, which has a panel and the pipe.
		cfg := fwtable.Config(data, true)
		raw, err := config.Serialize(cfg)
		if err != nil {
			t.Fatal(err)
		}
		od, err := opendisplaytest.New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := fwtable.Run(raw, true, data, od.Connect(), func(s fwtable.Step) bool {
			fault := opendisplaytest.NoFault
			if s.Fail {
				fault = opendisplaytest.RefreshError
			}
			od.Fail(len(od.Uploads())+1, fault)
			return true
		}, nil); err != nil {
			t.Fatalf("opendisplaytest: %v", err)
		}
		// Step 2: Check fakeDisplay.
		fd, err := fakeDisplayWith(fwtable.Config(data, false))
		if err != nil {
			t.Fatal(err)
		}
		if err := fwtable.Run(fd.cfg, false, data, fd, func(fwtable.Step) bool { return true }, nil); err != nil {
			t.Fatalf("fakeDisplay: %v", err)
		}
	})
}
