package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/transport/ble"
)

type oneShot struct {
	t         *testing.T
	fd        *fakeDisplay
	dir, file string
	flag      bool
	before    func()
}

// newOneShot gives a mono display with pipe and partial refresh, for commands
// that each open their own link.
func newOneShot(t *testing.T) *oneShot {
	c := panel{0, 64, 32}.config()
	c.Displays[0].TransmissionModes, c.Displays[0].PartialUpdateSupport = config.TransmissionPipeWrite, uint8(imaging.PartialRegions)
	fd, err := fakeDisplayWith(c)
	if err != nil {
		t.Fatal(err)
	}
	var o, e bytes.Buffer
	stdout, stderr, st.tty = &o, &e, false
	t.Cleanup(func() { stdout, stderr = os.Stdout, os.Stderr })
	dir := t.TempDir()
	return &oneShot{t: t, fd: fd, dir: dir, file: filepath.Join(dir, "state.bin")}
}

// open gives a new link with the reboot flag of the advert. The connect clears
// the flag on the display, as the firmware does.
func (o *oneShot) open(context.Context) (*link, error) {
	if f := o.before; f != nil {
		o.before = nil
		f()
	}
	dev, err := opendisplay.Open(&watchedDisplay{fakeDisplay: o.fd, t: o.t, shown: o.fd.image}, nil)
	l := &link{dev: dev, f: ble.Found{Name: "OD000000", Address: "AA:BB:CC:DD:EE:FF"}, rebooted: o.flag}
	o.flag = false
	return l, err
}

// run runs c with args as its own process does.
func (o *oneShot) run(c *command, args ...string) {
	o.t.Helper()
	body, err := c.parse(args, o.open)
	if err == nil {
		err = body(context.Background())
	}
	if err != nil {
		o.t.Fatalf("%s: %v", c.name, err)
	}
}

func TestStateReadAfterTheConnect(t *testing.T) {
	o := newOneShot(t)
	a, b := boxPNG(t, o.dir, 1, panel{0, 64, 32}), boxPNG(t, o.dir, 2, panel{0, 64, 32})
	o.run(uploadCmd, "-state", o.file, a)
	want := bytes.Clone(o.fd.image)
	o.before = func() { o.run(uploadCmd, "-state", o.file, b) }
	o.run(uploadCmd, "-state", o.file, a)
	if !bytes.Equal(o.fd.image, want) {
		t.Fatal("the panel keeps the frame of the other upload: the last upload sent nothing")
	}
}
