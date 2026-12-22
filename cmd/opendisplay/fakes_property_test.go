package main

import (
	"testing"

	opendisplay "github.com/cr2007/go-opendisplay"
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
		cfg := fwtable.Config(data, true)
		raw, err := config.Serialize(cfg)
		if err != nil {
			t.Fatal(err)
		}
		od, err := opendisplaytest.New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		l := od.Connect()
		d := fwtable.Display{Config: raw, W: 800, H: 480, Pipe: true, Faults: true}
		if err := fwtable.Run(d, data, func(s fwtable.Step) ([][]byte, bool) {
			fault := opendisplaytest.NoFault
			if s.Fail {
				fault = opendisplaytest.RefreshError
			}
			od.Fail(len(od.Uploads())+1, fault)
			return written(t, l, s.Frame), true
		}, nil); err != nil {
			t.Fatalf("opendisplaytest: %v", err)
		}
		fd, err := fakeDisplayWith(fwtable.Config(data, false))
		if err != nil {
			t.Fatal(err)
		}
		d = fwtable.Display{Config: fd.cfg}
		if err := fwtable.Run(d, data, func(s fwtable.Step) ([][]byte, bool) { return written(t, fd, s.Frame), true }, nil); err != nil {
			t.Fatalf("fakeDisplay: %v", err)
		}
	})
}

// written writes frame to tr and gives the replies that it queued.
func written(t *testing.T, tr opendisplay.Transport, frame []byte) [][]byte {
	t.Helper()
	if err := tr.Write(frame, true); err != nil {
		t.Fatal(err)
	}
	var got [][]byte
	for len(tr.Notifications()) > 0 {
		got = append(got, <-tr.Notifications())
	}
	return got
}
