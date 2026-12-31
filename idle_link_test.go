package opendisplay

import (
	"bytes"
	"errors"
	"image"
	"math/rand/v2"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/protocol"
)

const idleTime = 45 * time.Second

// onEachLink runs f in fake time on a display with no key, with a 2.x session and with a SEC2 session.
func onEachLink(t *testing.T, name string, f func(t *testing.T, fw *fakeFW)) {
	key := bytes.Repeat([]byte{7}, 16)
	for link, display := range map[string]func(*testing.T) *fakeFW{
		"no key": newFakeFW,
		"2.x":    func(t *testing.T) *fakeFW { fw := newFakeFW(t); fw.key = key; return fw },
		"SEC2":   func(t *testing.T) *fakeFW { fw := sec2Fake(t, key, secClaimed); fw.key = key; return fw },
	} {
		t.Run(name+", "+link, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fw := display(t)
				fw.pipe = true
				f(t, fw)
			})
		})
	}
}

// openOn opens the display fw through the link l.
func openOn(t *testing.T, l Transport, fw *fakeFW) *Device {
	t.Helper()
	d, err := Open(l, fw.key)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// reopen opens fw on a new link: it keeps its picture and its etag, but no session.
func reopen(t *testing.T, fw *fakeFW) *Device {
	t.Helper()
	fw.notes = make(chan []byte, 4096)
	fw.endSession()
	return openFake(t, fw)
}

// showOn updates the display from the picture before to p, checks the picture that it then shows,
// and gives the result.
func showOn(t *testing.T, d *Device, fw *fakeFW, s *imaging.PartialState, before, p *image.Paletted) UpdateResult {
	t.Helper()
	f := frameOf(t, p)
	res, err := d.Update(p, f, s, monoOpts)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	checkShown(t, fw, res, before, p, f)
	return res
}

// idlePictures gives a picture, and the same one with a box of noise that needs several data frames.
func idlePictures() (a, b *image.Paletted) {
	a, b = monoFrame(image.Rect(10, 10, 50, 50)), monoFrame(image.Rect(10, 10, 50, 50))
	r := rand.New(rand.NewPCG(1, 2))
	for i := range 200 * 150 {
		b.SetColorIndex(i%200, 100+i/200, uint8(r.IntN(2)))
	}
	return a, b
}

func TestIdleLinkStaysReady(t *testing.T) {
	for name, polls := range map[string]int{"a poll each second": 45, "no poll": 0} {
		onEachLink(t, name, func(t *testing.T, fw *fakeFW) {
			// Step 1: Show a picture on a display that ends each session after 30 s, also a busy one.
			const life = 30 * time.Second
			d := openOn(t, &expiringLink{fakeFW: fw, life: life}, fw)
			d.SetSessionTimeout(life)
			var s imaging.PartialState
			a, b := idlePictures()
			showOn(t, d, fw, &s, nil, a)
			// Step 2: Keep the link for 45 s, then change the picture.
			start := time.Now()
			for i := range polls {
				time.Sleep(idleTime / time.Duration(polls))
				if _, err := d.ReadMSD(); err != nil {
					t.Fatalf("poll %d: %v", i+1, err)
				}
			}
			time.Sleep(idleTime - time.Since(start))
			if got := showOn(t, d, fw, &s, a, b); got != UpdatedPartial {
				t.Errorf("the update is %v, want partial", got)
			}
		})
	}
}

func TestDropInTheIdleTime(t *testing.T) {
	for name, update := range map[string]bool{"a poll sees it": false, "a poll and an update see it": true} {
		onEachLink(t, name, func(t *testing.T, fw *fakeFW) {
			// Step 1: Drop the link in the idle time, when a session is also due for its renew.
			l := &cutLink{fakeFW: fw}
			d := openOn(t, l, fw)
			d.SetSessionTimeout(30 * time.Second)
			var s imaging.PartialState
			a, b := idlePictures()
			showOn(t, d, fw, &s, nil, a)
			time.Sleep(idleTime)
			l.drop(0)
			// Step 2: Each call must fail at once and send nothing.
			start := time.Now()
			_, err := d.ReadMSD()
			if update && errors.Is(err, ErrDisconnected) {
				_, err = d.Update(b, frameOf(t, b), &s, monoOpts)
			}
			notAtOnce := !errors.Is(err, ErrDisconnected) || time.Since(start) != 0 || l.after != 0
			if notAtOnce {
				t.Errorf("%v after %v and %d frames; want ErrDisconnected at once and no frame", err, time.Since(start), l.after)
			}
			// Step 3: On a new link the state must lead to the right picture, after a poll with no full frame.
			got := showOn(t, reopen(t, fw), fw, &s, a, b)
			if !update && got != UpdatedPartial {
				t.Errorf("the update on the new link is %v, want partial", got)
			}
		})
	}
}

func TestDropInEachUploadStage(t *testing.T) {
	for _, c := range []struct {
		name   string
		op     uint16
		nth    int
		unsent bool
		lose   int
		shown  bool
	}{
		{"before START", protocol.CmdPipeWriteStart, 1, true, 0, false},
		{"before the START reply", protocol.CmdPipeWriteStart, 1, false, 0, false},
		{"after the START reply", protocol.CmdPipeWriteData, 1, true, 0, false},
		{"in the data", protocol.CmdPipeWriteData, 3, false, 0, false},
		{"in the data, an ACK waits", protocol.CmdPipeWriteData, 10, true, 0, false},
		{"after the data", protocol.CmdPipeWriteEnd, 1, true, 0, false},
		{"before the END reply", protocol.CmdPipeWriteEnd, 1, false, 0, true},
		{"before the refresh result", protocol.CmdPipeWriteEnd, 1, false, 1, true},
	} {
		for _, kind := range []UpdateResult{UpdatedPartial, UpdatedFull} {
			t.Run(kind.String()+", "+c.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					// Step 1: For a partial, show the first picture. Then drop the link in the update.
					fw := newFakeFW(t)
					fw.pipe = true
					l := &cutLink{fakeFW: fw, unsent: c.unsent, lose: c.lose}
					d := openOn(t, l, fw)
					var s imaging.PartialState
					var before *image.Paletted
					a, b := idlePictures()
					if kind == UpdatedPartial {
						showOn(t, d, fw, &s, nil, a)
						before = a
					}
					n := 0
					l.at = func(op uint16) bool {
						if op == c.op {
							n++
						}
						return n == c.nth
					}
					_, err := d.Update(b, frameOf(t, b), &s, monoOpts)
					goesOn := !errors.Is(err, ErrDisconnected) || l.after != 0
					if goesOn {
						t.Errorf("%v, %d commands after the drop; want ErrDisconnected and none", err, l.after)
					}
					// Step 2: Send the same picture on a new link.
					if c.shown {
						before = b
					}
					showOn(t, reopen(t, fw), fw, &s, before, b)
				})
			})
		}
	}
}

func TestSessionThatTheDisplayDropsInTheIdleTime(t *testing.T) {
	for name, poll := range map[string]bool{"a poll first": true, "the update first": false} {
		onEachLink(t, name, func(t *testing.T, fw *fakeFW) {
			if fw.key == nil {
				return
			}
			d := openFake(t, fw)
			var s imaging.PartialState
			a, b := idlePictures()
			showOn(t, d, fw, &s, nil, a)
			time.Sleep(idleTime)
			// Step 1: Poll. A SEC2 display answers a poll with no session, so only the update can see its end.
			fw.endSession()
			var err error
			if poll {
				_, err = d.ReadMSD()
			}
			// Step 2: The first sealed command gives the error, and no upload starts.
			starts, pollSees := fw.pipeStarts+fw.directStarts, err != nil
			if !pollSees {
				_, err = d.Update(b, frameOf(t, b), &s, monoOpts)
			}
			if n := fw.pipeStarts + fw.directStarts - starts; !errors.Is(err, ErrSessionLost) || n != 0 {
				t.Fatalf("%v, %d more uploads; want ErrSessionLost and none", err, n)
			}
			// Step 3: The next call opens a new session by itself.
			if got := showOn(t, d, fw, &s, a, b); pollSees && got != UpdatedPartial {
				t.Errorf("the update after the poll is %v, want partial", got)
			}
		})
	}
}

type slowPoll struct {
	*fakeFW
	hold  bool
	held  []byte
	polls byte
}

// Write answers poll n with n in each byte. With hold, the reply waits until the next command.
func (l *slowPoll) Write(frame []byte, withResponse bool) error {
	l.sendHeld()
	if protocol.Code(frame) != protocol.CmdReadMSD {
		return l.fakeFW.Write(frame, withResponse)
	}
	l.polls++
	l.held = append([]byte{0x00, 0x44}, bytes.Repeat([]byte{l.polls}, 16)...)
	if !l.hold {
		l.sendHeld()
	}
	return nil
}

// sendHeld sends the reply that waits, if any.
func (l *slowPoll) sendHeld() {
	if l.held != nil {
		l.reply(l.held)
		l.held = nil
	}
}

func TestLatePollReplyCountsForNoOtherCommand(t *testing.T) {
	onEachLink(t, "late", func(t *testing.T, fw *fakeFW) {
		l := &slowPoll{fakeFW: fw}
		d := openOn(t, l, fw)
		var s imaging.PartialState
		a, b := idlePictures()
		showOn(t, d, fw, &s, nil, a)
		// Step 1: The reply of poll 1 comes after its limit and before poll 2.
		timeOut := func() {
			t.Helper()
			l.hold = true
			if _, err := d.ReadMSD(); !errors.Is(err, ErrTimeout) {
				t.Fatalf("a poll with no reply: %v, want ErrTimeout", err)
			}
			l.hold = false
		}
		timeOut()
		l.sendHeld()
		if msd, err := d.ReadMSD(); err != nil || msd[0] != 2 {
			t.Fatalf("poll 2 got the reply % x, %v; want its own", msd, err)
		}
		// Step 2: The reply of poll 3 comes after START went out.
		timeOut()
		if got := showOn(t, d, fw, &s, a, b); got != UpdatedPartial {
			t.Errorf("the update is %v, want partial", got)
		}
	})
}
