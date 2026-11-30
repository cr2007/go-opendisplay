package opendisplay

import (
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
// Update records the shown frame in state; persist state between runs with
// its MarshalBinary.
//
// state must be the only record of what the panel shows. After an upload
// without it (Send, or another program), state is stale. When the new frame
// differs from the stale frame, the display catches it (etag mismatch) and
// Update sends a full frame. When the new frame equals the stale frame,
// Update sends nothing: the display has no command that reports its etag.
// Invalidate state after such an upload. After a reboot, set o.Rebooted.
//
// shortcut: partial updates use the pipe (0x80) only. A display without
// pipe write gets full frames; add the 0x76 path if such a display needs it.
func (d *Device) Update(p *image.Paletted, f Frame, state *imaging.PartialState, o UploadOptions) (UpdateResult, error) {
	support := o.Partial
	n := state.Partials
	if !o.Pipe || o.FullAfter > 0 && n >= uint32(o.FullAfter) {
		support = imaging.PartialNone
	}
	r, res := imaging.ComputePartialRegion(p, state, support, o.Scheme)
	switch res {
	case imaging.PartialNoChange:
		if !o.Rebooted {
			return Unchanged, nil
		}
	case imaging.PartialRegion:
		ok, err := d.sendPartial(p, r, state, o)
		if ok || err != nil {
			if err == nil {
				state.Partials = n + 1
			}
			return UpdatedPartial, err
		}
	}
	etag := imaging.GenerateEtag()
	f.Etag = &etag
	auto, err := d.send(f, o)
	switch {
	case err != nil, auto: // the display holds no etag for this frame
		state.Invalidate()
	default:
		state.Commit(etag, p)
	}
	return UpdatedFull, err
}

// sendPartial sends rectangle r of p as a partial refresh against the
// frame in state. ok is false when the display refused the partial START;
// then nothing changed on the panel, and the caller sends a full frame.
func (d *Device) sendPartial(p *image.Paletted, r image.Rectangle, state *imaging.PartialState, o UploadOptions) (ok bool, err error) {
	o = withDefaults(o)
	oldSeg, err := imaging.EncodeSegmentWire(state.Last(), r, o.Scheme)
	if err != nil {
		return false, err
	}
	newSeg, err := imaging.EncodeSegmentWire(p, r, o.Scheme)
	if err != nil {
		return false, err
	}
	stream := append(oldSeg, newSeg...) // the firmware wants the old plane, then the new one
	compressed := imaging.Compress(stream)
	useCompr := len(compressed) < len(stream)
	geo := &protocol.PipePartial{OldEtag: state.Etag, X: uint16(r.Min.X), Y: uint16(r.Min.Y), W: uint16(r.Dx()), H: uint16(r.Dy())}
	params, useCompr, err := d.negotiatePipe(useCompr, len(stream), o, geo)
	if err != nil || params == nil {
		state.Invalidate() // a NACK clears the etag on the display
		return false, err
	}
	data := stream
	if useCompr {
		data = compressed
	}
	etag := imaging.GenerateEtag()
	auto, err := d.runPipe(data, *params, useCompr, Frame{Refresh: protocol.RefreshPartial, Etag: &etag}, o.Progress)
	switch {
	case err != nil, auto:
		// shortcut: no automatic full frame after a failure in the stream; the
		// next Update sends one, because the state is now empty.
		state.Invalidate()
	default:
		state.Commit(etag, p)
	}
	return true, err
}
