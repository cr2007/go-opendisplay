package opendisplay

import (
	"cmp"
	"errors"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/cr2007/go-opendisplay/protocol"
)

type cutLink struct {
	*fakeFW
	at          func(op uint16) bool
	unsent, cut bool
	lose, after int
}

// Write passes frame to the display. At the frame that at selects, it drops the link and the last
// lose replies (0: all), or the frame with unsent. It counts the later frames, but not the pipe data.
func (l *cutLink) Write(frame []byte, withResponse bool) error {
	if l.cut {
		if protocol.Code(frame) != protocol.CmdPipeWriteData {
			l.after++
		}
		return errors.New("not connected")
	}
	if l.at == nil || !l.at(protocol.Code(frame)) {
		return l.fakeFW.Write(frame, withResponse)
	}
	if l.unsent {
		l.drop(0)
		return errors.New("not connected")
	}
	err := l.fakeFW.Write(frame, withResponse)
	l.drop(cmp.Or(l.lose, len(l.notes)))
	return err
}

// drop closes the link. The last lose replies that wait get lost.
func (l *cutLink) drop(lose int) {
	l.cut = true
	n := len(l.notes)
	for i := range n {
		if reply := <-l.notes; i < n-lose {
			l.notes <- reply
		}
	}
	close(l.notes)
}

// TestLostReplyToTheLastFrameSaysWhatCanBe checks that an error after the last
// frame of an upload or a config write says that the display can have done it,
// and that an earlier error does not.
func TestLostReplyToTheLastFrameSaysWhatCanBe(t *testing.T) {
	const image, conf = "it can show the new image", "it can hold the new config"
	at := func(op uint16) func(uint16) bool { return func(o uint16) bool { return o == op } }
	raw := Frame{Data: make([]byte, 48000)}
	last := func(op uint16, frames int) func(uint16) bool {
		n := 0
		return func(o uint16) bool {
			if o == op {
				n++
			}
			return n == frames
		}
	}
	send := func(o UploadOptions) func(*Device) error { return func(d *Device) error { return d.Send(raw, o) } }
	write := func(n int) func(*Device) error {
		return func(d *Device) error { return d.WriteConfig(make([]byte, n)) }
	}
	direct, pipe := send(UploadOptions{}), send(UploadOptions{Pipe: true})
	for _, c := range []struct {
		name    string
		autoEnd bool
		at      func(uint16) bool
		run     func(*Device) error
		want    string
		done    func(*fakeFW) bool
	}{
		{"direct START", false, at(protocol.CmdDirectWriteStart), direct, "", nil},
		{"direct first DATA", false, at(protocol.CmdDirectWriteData), direct, "", nil},
		{"direct END", false, at(protocol.CmdDirectWriteEnd), direct, image, func(f *fakeFW) bool { return f.image != nil }},
		{"direct last DATA that ends the write", true, last(protocol.CmdDirectWriteData, 209), direct, image, func(f *fakeFW) bool { return f.image != nil }},
		{"pipe first DATA", false, at(protocol.CmdPipeWriteData), pipe, "", nil},
		{"pipe last DATA that ends the pipe", false, last(protocol.CmdPipeWriteData, 200), pipe, image, func(f *fakeFW) bool { return f.image != nil }},
		{"config of one frame", false, at(protocol.CmdConfigWrite), write(100), conf, func(f *fakeFW) bool { return f.saves == 1 }},
		{"config first frame", false, at(protocol.CmdConfigWrite), write(300), "", nil},
		{"config last frame", false, at(protocol.CmdConfigChunk), write(300), conf, func(f *fakeFW) bool { return f.saves == 1 }},
		{"config middle frame", false, at(protocol.CmdConfigChunk), write(500), "", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			fw := newFakeFW(t)
			fw.pipe, fw.autoEnd = true, c.autoEnd
			d, err := Open(&cutLink{fakeFW: fw, at: c.at}, nil)
			if err != nil {
				t.Fatal(err)
			}
			err = c.run(d)
			said := err != nil && strings.Contains(err.Error(), "can ")
			wrongText := !errors.Is(err, ErrDisconnected) || said != (c.want != "") || !strings.Contains(err.Error(), c.want)
			if wrongText {
				t.Errorf("error %v, want a lost link and %q", err, c.want)
			}
			if c.done != nil && !c.done(fw) {
				t.Error("the display did not finish: the case does not prove the text")
			}
		})
	}
}

type muteLink struct {
	*fakeFW
	data int
}

// Write passes frame to the display, and drops each reply from pipe data frame 200 on.
func (l *muteLink) Write(frame []byte, withResponse bool) error {
	err := l.fakeFW.Write(frame, withResponse)
	if protocol.Code(frame) == protocol.CmdPipeWriteData {
		l.data++
	}
	for l.data >= 200 && len(l.notes) > 0 {
		<-l.notes
	}
	return err
}

// TestSilenceAfterThePipeDataSaysTheImageCanShow checks the error of a display
// that shows the image at its last data frame and then says nothing.
func TestSilenceAfterThePipeDataSaysTheImageCanShow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fw := newFakeFW(t)
		fw.pipe = true
		d, err := Open(&muteLink{fakeFW: fw}, nil)
		if err != nil {
			t.Fatal(err)
		}
		err = d.Send(Frame{Data: make([]byte, 48000)}, UploadOptions{Pipe: true})
		wrongText := err == nil || !strings.Contains(err.Error(), "it can show the new image") || fw.image == nil
		if wrongText {
			t.Errorf("error %v, image shown %t; want a shown image and the text", err, fw.image != nil)
		}
	})
}

// TestClosedLinkBeforeTheLastFrameClaimsNothing checks that a link that closed
// before the last config frame went out does not say that the config can be saved.
func TestClosedLinkBeforeTheLastFrameClaimsNothing(t *testing.T) {
	fw := newFakeFW(t)
	d, err := Open(&closeAfterACK{fakeFW: fw}, nil)
	if err != nil {
		t.Fatal(err)
	}
	err = d.WriteConfig(make([]byte, 300))
	claimed := !errors.Is(err, ErrDisconnected) || strings.Contains(err.Error(), "can hold") || fw.saves != 0
	if claimed {
		t.Errorf("error %v, %d saves; want only the lost link", err, fw.saves)
	}
}

type closeAfterACK struct{ *fakeFW }

// Write answers the frame, then closes the link: the ACK still arrives.
func (l *closeAfterACK) Write(frame []byte, withResponse bool) error {
	err := l.fakeFW.Write(frame, withResponse)
	close(l.notes)
	return err
}

// TestVolumeWithNoRestartSaysTheVolumeIsSaved checks the error of a link that
// closes after the config ACK and before the restart.
func TestVolumeWithNoRestartSaysTheVolumeIsSaved(t *testing.T) {
	fw := newFakeFW(t)
	c := buzzerConfig(t)
	d, err := Open(&closeAtSave{fw}, nil)
	if err != nil {
		t.Fatal(err)
	}
	err = d.SetBuzzerVolume(c, 10)
	wrongText := !errors.Is(err, ErrDisconnected) || !strings.Contains(err.Error(), "has the new volume") || fw.saves != 1
	if wrongText {
		t.Errorf("error %v, %d saves; want the saved volume and the lost link", err, fw.saves)
	}
}

type closeAtSave struct {
	*fakeFW
}

// Write answers the frame, and closes the link after the frame that saves the config.
func (l *closeAtSave) Write(frame []byte, withResponse bool) error {
	err := l.fakeFW.Write(frame, withResponse)
	if l.saves > 0 {
		close(l.notes)
	}
	return err
}
