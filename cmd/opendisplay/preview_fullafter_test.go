package main

import (
	"context"
	"testing"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/imaging"
)

func TestPreviewUploadOptionsMatchUpload(t *testing.T) {
	p := panel{0, 64, 32}
	cfg := p.config()
	cfg.Displays[0].TransmissionModes, cfg.Displays[0].PartialUpdateSupport = config.TransmissionPipeWrite, uint8(imaging.PartialRegions)
	old := previewShell
	previewShell = func(ctx context.Context, _ *devFlags) (*shell, error) {
		fd, err := fakeDisplayWith(cfg)
		if err != nil {
			return nil, err
		}
		dev, err := opendisplay.Open(fd, nil)
		if err != nil {
			return nil, err
		}
		l := &link{dev: dev}
		if _, err := l.config(); err != nil {
			return nil, err
		}
		return &shell{base: ctx, l: l}, nil
	}
	t.Cleanup(func() { previewShell = old })
	msg := connectPreview(t.Context(), &devFlags{})
	if msg.err != nil {
		t.Fatal(msg.err)
	}
	if !msg.uo.Pipe || msg.uo.FullAfter != defaultFullAfter {
		t.Errorf("preview options: pipe %v, full-after %d; want true and %d", msg.uo.Pipe, msg.uo.FullAfter, defaultFullAfter)
	}
}
