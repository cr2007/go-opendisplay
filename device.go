// Package opendisplay talks to OpenDisplay e-paper firmware over BLE.
//
// It is a Go port of py-opendisplay. The wire format lives in package
// protocol, the BLE link in package transport/ble.
package opendisplay

import (
	"cmp"
	"errors"
	"fmt"
	"time"

	"github.com/cr2007/go-opendisplay/payload"
	"github.com/cr2007/go-opendisplay/protocol"
)

// Transport is a connected link that carries command frames.
type Transport interface {
	// Write sends one frame. withResponse=false asks for a write without
	// response where the link supports it.
	Write(frame []byte, withResponse bool) error
	// Notifications delivers each inbound frame. It is closed on disconnect.
	Notifications() <-chan []byte
	// MaxFrame is the largest frame the link carries in one write.
	MaxFrame() int
	Close() error
}

// Timeouts (from py-opendisplay; the firmware can block SPI for ~60 s).
const (
	authTimeout      = 5 * time.Second
	ackTimeout       = 5 * time.Second
	firstChunkWait   = 10 * time.Second
	dataACKTimeout   = 90 * time.Second
	endACKTimeout    = 90 * time.Second
	refreshTimeout   = 90 * time.Second
	pipeStartTimeout = 30 * time.Second
	pipeDataCompr    = 5 * time.Second
	pipeDataRaw      = 90 * time.Second
	pipeTailFlush    = 500 * time.Millisecond
)

// Errors a caller may want to tell apart.
var (
	ErrTimeout        = errors.New("opendisplay: no response in time")
	ErrDisconnected   = errors.New("opendisplay: link closed")
	ErrAuthRequired   = errors.New("opendisplay: device requires an encryption key")
	ErrIntegrity      = errors.New("opendisplay: device could not decrypt the command (not executed)")
	ErrRefreshTimeout = errors.New("opendisplay: display refresh timed out (0x74)")
	ErrNeedsMigration = errors.New("opendisplay: device needs a firmware 3.0 config migration")
	ErrPanelBusy      = errors.New("opendisplay: panel is busy")
)

// frameRW is the frame-level I/O that the handshake and uploads use.
type frameRW interface {
	write(frame []byte, withResponse bool) error
	read(timeout time.Duration) ([]byte, error)
	roundTrip(frame []byte, timeout time.Duration) ([]byte, error)
}

// Device is one connected display. A Device is not safe for concurrent use:
// commands share one reply channel.
type Device struct {
	t       Transport
	sess    sealer
	key     []byte
	timeout time.Duration // session timeout reported by config, 0 if none

	pipeProbed, pipeOK bool
	sec2               bool // the display is firmware 3.x and asks for SEC2
	renewing           bool
}

// Open wraps a connected transport. With a key it authenticates first: the
// 2.x handshake, or SEC2 when a firmware 3.x display refuses it as claimed.
// Without a key it works only with a device that has encryption off.
func Open(t Transport, key []byte) (*Device, error) {
	d := &Device{t: t, key: key}
	if key != nil {
		s, err := d.authenticate()
		if err != nil {
			return nil, err
		}
		d.sess = s
	}
	return d, nil
}

// authenticate opens a session of the kind the display asks for. On an
// unclaimed 3.x display it returns nil: the display is open.
func (d *Device) authenticate() (sealer, error) {
	if !d.sec2 {
		s, err := authenticate(d, d.key)
		var ae *protocol.AuthError
		if !errors.As(err, &ae) {
			return s, err
		}
		switch ae.Status {
		case protocol.AuthV2Required:
		case protocol.AuthNotConfig:
			// 2.x without encryption and unclaimed 3.x give the same answer.
			if v, verr := d.FirmwareVersion(); verr != nil || v.Major < 3 {
				return nil, err
			}
			d.sec2 = true
			return nil, nil
		default:
			return nil, err
		}
		d.sec2 = true
	}
	s, err := sec2Authenticate(d, d.key, d.t.MaxFrame())
	if s == nil {
		return nil, err // a nil *sec2Session in a sealer is not nil
	}
	return s, err
}

// Close ends the session and the link.
func (d *Device) Close() error { return d.t.Close() }

// Encrypted reports whether a session (2.x or SEC2) is active.
func (d *Device) Encrypted() bool { return d.sess != nil }

// Unclaimed reports a firmware 3.x display that Open got a key for, but that
// is not claimed: it is open to all, and the key is not in use.
func (d *Device) Unclaimed() bool { return d.key != nil && d.sec2 && d.sess == nil }

// SetSessionTimeout makes the device re-authenticate at 90% of the given
// lifetime (the security config's session_timeout_seconds).
func (d *Device) SetSessionTimeout(t time.Duration) { d.timeout = t }

// drain drops stale frames. It reports whether the link is closed.
func (d *Device) drain() (closed bool) {
	for {
		select {
		case _, ok := <-d.t.Notifications():
			if !ok {
				return true
			}
		default:
			return false
		}
	}
}

func (d *Device) write(frame []byte, withResponse bool) error {
	if d.sess != nil {
		var err error
		if frame, err = d.sess.wrap(frame); err != nil {
			return err
		}
	}
	return d.t.Write(frame, withResponse)
}

func (d *Device) read(timeout time.Duration) ([]byte, error) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case raw, ok := <-d.t.Notifications():
			if !ok {
				return nil, ErrDisconnected
			}
			if d.sess != nil && d.sess.isSealed(raw) {
				pt, err := d.sess.open(raw)
				if errors.Is(err, errDiscard) {
					continue
				}
				return pt, err
			}
			if d.sess != nil && !d.sess.acceptPlain(raw) {
				continue
			}
			switch {
			case protocol.IsAuthRequired(raw):
				return nil, ErrAuthRequired
			case protocol.IsIntegrityFailure(raw):
				return nil, fmt.Errorf("command 0x%04x: %w", protocol.Code(raw), ErrIntegrity)
			}
			return raw, nil
		case <-timer.C:
			return nil, ErrTimeout
		}
	}
}

// roundTrip drops stale frames, renews an old session, writes and reads.
func (d *Device) roundTrip(frame []byte, timeout time.Duration) ([]byte, error) {
	if err := d.renew(); err != nil {
		return nil, err
	}
	if d.drain() {
		return nil, ErrDisconnected
	}
	if err := d.write(frame, true); err != nil {
		return nil, d.dropped(err)
	}
	resp, err := d.read(timeout)
	// A late repeat of the step-1 challenge is no reply to another command.
	for range 2 {
		if err != nil || protocol.Code(frame) == protocol.CmdAuthenticate || !protocol.IsAuthChallenge(resp) {
			break
		}
		resp, err = d.read(timeout)
	}
	return resp, err
}

// dropped returns ErrDisconnected if the link closes within 1 s of the
// failed write that gave err, else err.
func (d *Device) dropped(err error) error {
	if _, rerr := d.read(time.Second); errors.Is(rerr, ErrDisconnected) {
		return ErrDisconnected
	}
	return err
}

func (d *Device) renew() error {
	if d.sess == nil || d.renewing {
		return nil
	}
	life := cmp.Or(d.timeout, d.sess.lifetime())
	if life == 0 || time.Since(d.sess.since()) < life*9/10 {
		return nil
	}
	d.renewing = true // the roundTrips of the handshake must not start a second renew
	defer func() { d.renewing = false }()
	s, err := d.authenticate()
	if err == nil && s == nil {
		err = errors.New("the display is no longer claimed")
	}
	if err != nil {
		return fmt.Errorf("re-authenticate: %w", err) // keep the old session: never fall back to plaintext
	}
	d.sess = s
	return nil
}

func (d *Device) expectACK(frame []byte, op uint16, timeout time.Duration) error {
	resp, err := d.roundTrip(frame, timeout)
	if err != nil {
		return err
	}
	if !protocol.IsACK(resp, op) {
		return fmt.Errorf("command 0x%04x: unexpected reply % x", op, resp)
	}
	return nil
}

// FirmwareVersion reads 0x0043. It works before authentication.
func (d *Device) FirmwareVersion() (payload.FirmwareVersion, error) {
	resp, err := d.roundTrip(protocol.Frame(protocol.CmdFirmwareVersion), ackTimeout)
	if err != nil {
		return payload.FirmwareVersion{}, err
	}
	return payload.ParseFirmwareVersion(resp)
}

// ReadConfig reads the raw TLV config (0x0040), reassembled.
func (d *Device) ReadConfig() ([]byte, error) {
	resp, err := d.roundTrip(protocol.Frame(protocol.CmdConfigRead), ackTimeout)
	var r protocol.ConfigReader
	for err == nil {
		var done bool
		if done, err = r.Add(resp); done {
			return r.Bytes(), nil
		}
		if err == nil {
			resp, err = d.read(ackTimeout)
		}
	}
	return nil, err
}

// WriteConfig writes a raw TLV config (0x0041, then 0x0042 chunks).
func (d *Device) WriteConfig(data []byte) error {
	first, rest := protocol.ConfigWrite(data)
	if err := d.expectConfigACK(first, protocol.CmdConfigWrite); err != nil {
		return err
	}
	for _, c := range rest {
		if err := d.expectConfigACK(c, protocol.CmdConfigChunk); err != nil {
			return err
		}
	}
	return nil
}

func (d *Device) expectConfigACK(frame []byte, op uint16) error {
	resp, err := d.roundTrip(frame, ackTimeout)
	if err != nil {
		return err
	}
	if code, ok := protocol.NACK(resp, op); ok {
		return fmt.Errorf("config write refused by device (0x%02x)", code)
	}
	if !protocol.IsACK(resp, op) {
		return fmt.Errorf("config write: unexpected reply % x", resp)
	}
	return nil
}

// ClearConfig erases the stored config (0x0045).
func (d *Device) ClearConfig() error {
	return d.expectACK(protocol.Frame(protocol.CmdConfigClear), protocol.CmdConfigClear, ackTimeout)
}

// ReadMSD reads the 16-byte manufacturer data record (0x0044).
func (d *Device) ReadMSD() ([]byte, error) {
	resp, err := d.roundTrip(protocol.Frame(protocol.CmdReadMSD), ackTimeout)
	if err != nil {
		return nil, err
	}
	if !protocol.IsACK(resp, protocol.CmdReadMSD) || len(resp) < 18 {
		return nil, fmt.Errorf("read msd: unexpected reply % x", resp)
	}
	return resp[2:18], nil
}

// ReadIdent reads the device identity (0x0046).
func (d *Device) ReadIdent() (payload.DeviceIdent, error) {
	resp, err := d.roundTrip(protocol.Frame(protocol.CmdReadIdent), ackTimeout)
	if err != nil {
		return payload.DeviceIdent{}, err
	}
	return payload.ParseIdent(resp)
}

// Reboot resets the device. The link drops; that is success.
func (d *Device) Reboot() error { return d.fireAndForget(protocol.Frame(protocol.CmdReboot)) }

// DeepSleep puts the device to sleep. seconds > 0 sets a one-shot wake timer.
// A NACK means the device refused and is still awake.
func (d *Device) DeepSleep(seconds int) error {
	if seconds > 0xFFFF {
		return fmt.Errorf("deep sleep: %d seconds is above the 65535 limit", seconds)
	}
	return d.fireAndForgetNACK(protocol.DeepSleep(seconds), protocol.CmdDeepSleep, map[byte]string{
		0x00: "deep sleep is not supported on this target",
		0x01: "deep sleep is disabled in the config",
		0x02: "device is mains powered and refuses to sleep",
	})
}

// PowerOff cuts the power rail (boards with a power latch only).
func (d *Device) PowerOff() error {
	return d.fireAndForgetNACK(protocol.Frame(protocol.CmdPowerOff), protocol.CmdPowerOff, map[byte]string{
		0x00: "power off is not supported (no power latch)",
	})
}

func (d *Device) fireAndForget(frame []byte) error {
	if d.drain() {
		return ErrDisconnected // nothing was sent
	}
	if err := d.write(frame, false); err != nil {
		// A link that drops during the write (Reboot, PowerOff) is success.
		if err = d.dropped(err); err == ErrDisconnected {
			return nil
		}
		return err
	}
	return nil
}

func (d *Device) fireAndForgetNACK(frame []byte, op uint16, reasons map[byte]string) error {
	if err := d.fireAndForget(frame); err != nil {
		return err
	}
	resp, err := d.read(2 * time.Second)
	if err != nil {
		return nil // silence or a dropped link means delivered
	}
	if code, ok := protocol.NACK(resp, op); ok {
		if r, ok := reasons[code]; ok {
			return errors.New(r)
		}
		return fmt.Errorf("command 0x%04x refused (0x%02x)", op, code)
	}
	return nil
}

// LED starts an LED flash pattern (0x0073).
func (d *Device) LED(instance byte, cfg payload.LedFlashConfig) error {
	b, err := cfg.Bytes()
	if err != nil {
		return err
	}
	return d.expectACK(protocol.Frame(protocol.CmdLEDActivate, []byte{instance}, b), protocol.CmdLEDActivate, 30*time.Second)
}

// LEDStop stops an LED pattern (0x0075).
func (d *Device) LEDStop(instance byte) error {
	return d.expectACK(protocol.Frame(protocol.CmdLEDStop, []byte{instance}), protocol.CmdLEDStop, ackTimeout)
}

// Buzzer plays a buzzer pattern (0x0077).
func (d *Device) Buzzer(instance byte, cfg payload.BuzzerActivateConfig) error {
	b, err := cfg.Bytes()
	if err != nil {
		return err
	}
	return d.expectACK(protocol.Frame(protocol.CmdBuzzer, []byte{instance}, b), protocol.CmdBuzzer, 30*time.Second)
}

// Raw sends one plaintext frame (sealed if a session is active) and returns
// the reply. With wait=0 it does not read.
func (d *Device) Raw(frame []byte, wait time.Duration) ([]byte, error) {
	if wait == 0 {
		return nil, d.fireAndForget(frame)
	}
	return d.roundTrip(frame, wait)
}
