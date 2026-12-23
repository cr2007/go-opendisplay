package opendisplay

import (
	"errors"
	"image"

	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/protocol"
)

// UpdateResult says how Update showed a frame.
type UpdateResult int

// UpdateResult values.
const (
	UpdatedFull    UpdateResult = iota // a full frame, with a new etag
	UpdatedPartial                     // a partial refresh of the changed rectangle
	Unchanged                          // no pixel changed; nothing went out, or only the check of o.Verify
)

func (r UpdateResult) String() string {
	return [...]string{"full", "partial", "unchanged"}[r]
}

// Update shows frame p, encoded as f. When state holds the frame that the
// display shows and o allows it (pipe write, a mono panel, partial support),
// it sends only the changed rectangle as a partial refresh: no full flash.
// Else it sends f with a new etag, so that the next frame can be partial.
// When the display refuses the partial stream, Update sends f in the same
// call; a lost link or a lost session returns the error.
// Update records the shown frame in state; persist state between runs with
// its MarshalBinary. When the display ends an upload itself, with no END,
// Update clears state.
//
// state must be the only record of what the panel shows. After an upload
// without it (Send, or another program), state is stale. When the new frame
// differs from the stale frame, the display catches it (etag mismatch) and
// Update sends a full frame. When the new frame equals the stale frame and a
// partial is allowed, Update sends nothing: the display has no command that
// reports its etag. When a partial is not allowed, Update sends a full frame.
// Invalidate state after such an upload, or set o.Verify. After a reboot, set o.Rebooted.
// Like [Device.Send], Update first waits until a melody of [Device.Buzzer] ends.
// An error can come after the display got the frame, for example a lost refresh
// reply. Update then clears state, so the next Update sends a full frame.
func (d *Device) Update(p *image.Paletted, f Frame, state *imaging.PartialState, o UploadOptions) (UpdateResult, error) {
	// Step 1: Wait for the buzzer.
	if err := d.waitBuzzer(); err != nil {
		return 0, err
	}
	// Step 2: Find the changed rectangle.
	support := o.Partial
	n := state.Partials
	if !d.partialAllowed(p, state, o) {
		support = imaging.PartialNone
	}
	r, res := imaging.ComputePartialRegion(p, state, support, o.Scheme)
	// Step 3: Send nothing, or the changed or checked rectangle as a partial.
	done, count := UpdatedPartial, n+1
	if res == imaging.PartialNoChange && !o.Rebooted {
		if !o.Verify {
			return Unchanged, nil
		}
		r, res, done, count = checkRect(p, support), imaging.PartialRegion, Unchanged, n
	}
	if res == imaging.PartialRegion {
		ok, err := d.sendPartial(p, r, state, o)
		if ok && err == nil {
			state.Partials = count
		}
		if partialEnds(ok, err) {
			return done, err
		}
	}
	// Step 4: Send the full frame with a new etag, and record it.
	etag := imaging.GenerateEtag()
	f.Etag = &etag
	auto, err := d.send(f, o)
	d.etagLost = auto
	switch {
	case err != nil, auto:
		state.Invalidate()
	default:
		state.Commit(etag, p)
	}
	return UpdatedFull, err
}

// partialEnds reports whether Update ends after a partial: it worked, or its
// error would stop a full frame too.
func partialEnds(ok bool, err error) bool {
	if err == nil {
		return ok
	}
	return !ok || errors.Is(err, ErrDisconnected) || errors.Is(err, ErrSessionLost)
}

// checkRect gives the smallest rectangle of p that support allows.
func checkRect(p *image.Paletted, support imaging.PartialUpdateSupport) image.Rectangle {
	if r := image.Rect(0, 0, 8, 1); support != imaging.PartialFullFrame && p.Rect.Dx() >= 8 {
		return r
	}
	return image.Rect(0, 0, p.Rect.Dx(), p.Rect.Dy())
}

// partialAllowed reports whether Update may send p as a partial refresh: the
// pipe is allowed, the display has the etag, FullAfter is not reached, and at
// most FullShare changed.
func (d *Device) partialAllowed(p *image.Paletted, state *imaging.PartialState, o UploadOptions) bool {
	if !d.pipeAllowed(o) || d.etagLost {
		return false
	}
	underCount := o.FullAfter <= 0 || state.Partials < uint32(o.FullAfter)
	smallChange := o.FullShare <= 0 || changedShare(state.Last(), p) <= o.FullShare
	return underCount && smallChange && d.room() >= partialStartRoom
}

// changedShare gives the share of the pixels of b whose index differs in a.
// It is 1 when a is nil or has another size; the origins can differ.
func changedShare(a, b *image.Paletted) float64 {
	if a == nil || a.Rect.Size() != b.Rect.Size() {
		return 1
	}
	n := 0
	for y := range b.Rect.Dy() {
		ra, rb := a.Pix[y*a.Stride:], b.Pix[y*b.Stride:]
		for x := range b.Rect.Dx() {
			if ra[x] != rb[x] {
				n++
			}
		}
	}
	return float64(n) / (float64(b.Rect.Dx()) * float64(b.Rect.Dy()))
}

// sendPartial sends the rectangle r of p as a partial pipe refresh. ok is false
// when no partial data went out.
func (d *Device) sendPartial(p *image.Paletted, r image.Rectangle, state *imaging.PartialState, o UploadOptions) (ok bool, err error) {
	// Step 1: encode the old and new rectangle
	o = withDefaults(o)
	oldSeg, err := imaging.EncodeSegmentWire(state.Last(), r, o.Scheme)
	if err != nil {
		return false, err
	}
	newSeg, err := imaging.EncodeSegmentWire(p, r, o.Scheme)
	if err != nil {
		return false, err
	}
	stream := append(oldSeg, newSeg...)
	compressed := imaging.Compress(stream)
	useCompr := len(compressed) < len(stream)
	// Step 2: start the partial pipe
	geo := &protocol.PipePartial{OldEtag: state.Etag, X: uint16(r.Min.X), Y: uint16(r.Min.Y), W: uint16(r.Dx()), H: uint16(r.Dy())}
	params, useCompr, err := d.negotiatePipe(useCompr, len(stream), o, geo)
	if err != nil || params == nil {
		state.Invalidate()
		return false, err
	}
	// Step 3: send the data and keep the state
	data := stream
	if useCompr {
		data = compressed
	}
	etag := imaging.GenerateEtag()
	auto, err := d.runPipe(data, *params, useCompr, Frame{Refresh: protocol.RefreshPartial, Etag: &etag}, o.Progress)
	switch {
	case err != nil, auto:
		state.Invalidate()
	default:
		state.Commit(etag, p)
	}
	return true, err
}
