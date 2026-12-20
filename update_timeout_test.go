package opendisplay

import (
	"errors"
	"image"
	"testing"

	"github.com/cr2007/go-opendisplay/imaging"
)

func TestUpdateAfterTimedOutSendGoesFull(t *testing.T) {
	fw, d := pipeFake(t)
	var s imaging.PartialState
	p1, p2, p3 := monoFrame(image.Rect(10, 10, 50, 50)), monoFrame(image.Rect(400, 200, 500, 300)), monoFrame(image.Rect(10, 10, 60, 50))
	if _, err := d.Update(p1, frameOf(t, p1), &s, monoOpts); err != nil {
		t.Fatal(err)
	}
	fw.refreshFails = 1
	if err := d.Send(frameOf(t, p2), monoOpts); !errors.Is(err, ErrRefreshTimeout) {
		t.Fatalf("send: %v, want ErrRefreshTimeout", err)
	}
	fw.refreshFails = 0
	if res, err := d.Update(p3, frameOf(t, p3), &s, monoOpts); err != nil || res != UpdatedFull {
		t.Fatalf("update on a panel that shows another frame: %v, %v; want a full frame", res, err)
	}
}
