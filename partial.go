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
	Unchanged                          // no pixel changed, so nothing was sent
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
// its MarshalBinary.
//
// state must be the only record of what the panel shows. After an upload
// without it (Send, or another program), state is stale. When the new frame
// differs from the stale frame, the display catches it (etag mismatch) and
// Update sends a full frame. When the new frame equals the stale frame,
// Update sends nothing: the display has no command that reports its etag.
// Invalidate state after such an upload. After a reboot, set o.Rebooted.
// An error can come after the display got the frame, for example a lost refresh
// reply. Update then clears state, so the next Update sends a full frame.
func (d *Device) Update(p *image.Paletted, f Frame, state *imaging.PartialState, o UploadOptions) (UpdateResult, error) {
	// Step 1: Find the changed rectangle.
	support := o.Partial
	n := state.Partials
	if !d.partialAllowed(p, state, o) {
		support = imaging.PartialNone
	}
	r, res := imaging.ComputePartialRegion(p, state, support, o.Scheme)
	// Step 2: Send nothing, or the rectangle as a partial refresh.
	switch res {
	case imaging.PartialNoChange:
		if !o.Rebooted {
			return Unchanged, nil
		}
	case imaging.PartialRegion:
		ok, err := d.sendPartial(p, r, state, o)
		if ok && err == nil {
			state.Partials = n + 1
			return UpdatedPartial, nil
		}
		if err != nil && (!ok || errors.Is(err, ErrDisconnected) || errors.Is(err, ErrSessionLost)) {
			return UpdatedPartial, err
		}
	}
	// Step 3: Send the full frame with a new etag.
	etag := imaging.GenerateEtag()
	f.Etag = &etag
	auto, err := d.send(f, o)
	switch {
	case err != nil, auto:
		state.Invalidate()
	default:
		state.Commit(etag, p)
	}
	return UpdatedFull, err
}

// partialAllowed reports whether Update may send p as a partial refresh: the
// pipe is allowed, FullAfter is not reached, and at most FullShare changed.
func (d *Device) partialAllowed(p *image.Paletted, state *imaging.PartialState, o UploadOptions) bool {
	return d.pipeAllowed(o) && (o.FullAfter <= 0 || state.Partials < uint32(o.FullAfter)) &&
		(o.FullShare <= 0 || changedShare(state.Last(), p) <= o.FullShare)
}

// changedShare gives the share of the pixels of b whose index differs in a.
// It is 1 when a is nil or has other bounds.
func changedShare(a, b *image.Paletted) float64 {
	if a == nil || a.Bounds() != b.Bounds() {
		return 1
	}
	n := 0
	for y := b.Rect.Min.Y; y < b.Rect.Max.Y; y++ {
		ra, rb := a.Pix[a.PixOffset(a.Rect.Min.X, y):], b.Pix[b.PixOffset(b.Rect.Min.X, y):]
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
	// Step 1: Encode the old and the new rectangle.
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
	// Step 2: Start a partial pipe.
	geo := &protocol.PipePartial{OldEtag: state.Etag, X: uint16(r.Min.X), Y: uint16(r.Min.Y), W: uint16(r.Dx()), H: uint16(r.Dy())}
	params, useCompr, err := d.negotiatePipe(useCompr, len(stream), o, geo)
	if err != nil || params == nil {
		state.Invalidate()
		return false, err
	}
	// Step 3: Send the stream and record what the display shows.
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
