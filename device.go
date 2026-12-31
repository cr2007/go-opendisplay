// Package opendisplay talks to OpenDisplay e-paper firmware over BLE.
//
// It is a Go port of py-opendisplay. The wire format lives in package
// protocol, the BLE link in package transport/ble.
package opendisplay

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"time"

	"github.com/cr2007/go-opendisplay/config"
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

const (
	authTimeout      = 5 * time.Second
	ackTimeout       = 5 * time.Second
	configRetries    = 2
	configQuiet      = 500 * time.Millisecond
	configReadLimit  = time.Minute
	firstChunkWait   = 10 * time.Second
	dataACKTimeout   = 90 * time.Second
	endACKTimeout    = 90 * time.Second
	refreshTimeout   = 90 * time.Second
	pipeStartTimeout = 30 * time.Second
	pipeDataCompr    = 5 * time.Second
	pipeDataRaw      = 90 * time.Second
	pipeTailFlush    = 500 * time.Millisecond
	pipeTailPTO      = 5

	uploadSessionMargin = 2 * time.Minute

	uploadSendMargin = time.Minute
	defaultByteTime  = time.Millisecond
	rateMinBytes     = 4096
	configReadFrame  = 100
)

// Errors a caller may want to tell apart.
var (
	ErrTimeout        = errors.New("opendisplay: no response in time")
	ErrDisconnected   = errors.New("opendisplay: link closed")
	ErrAuthRequired   = errors.New("opendisplay: device requires an encryption key")
	ErrIntegrity      = errors.New("opendisplay: device could not decrypt the command (not executed)")
	ErrRefreshTimeout = errors.New("opendisplay: display refresh timed out (0x74)")
	ErrRefreshFailed  = refused("opendisplay: display refresh failed; the display refused it after it took the frame")
	ErrNoConfig       = refused("opendisplay: the display holds no config")
	ErrNeedsMigration = refused("opendisplay: device needs a firmware 3.0 config migration")
	ErrPanelBusy      = refused("opendisplay: panel is busy")
	ErrUnclaimed      = errors.New("opendisplay: the display says that it is unclaimed, so the key is not in use. Keep the key file: a display that is not yours can also say this. After a factory reset, claim the display again")
	ErrClaimMode      = refused("opendisplay: the display is in claim mode and refuses this command; claim it or leave claim mode")
	ErrClaimFirst     = refused("opendisplay: the display is not claimed and refuses this command; claim it first")
	ErrQuarantined    = refused("opendisplay: a claim failed less than 10 minutes ago and the display refuses this command; wait, power-cycle it, or claim it")
)

// ErrRefused matches each error for a command that the display answered with a refusal (NACK),
// also [ErrPanelBusy], [ErrNoConfig] and the other errors above that say so. A lost link, a
// timeout, a key problem and a [Sec2Error] do not match.
var ErrRefused = errors.New("opendisplay: the display refused the command")

type refusal string

func (r refusal) Error() string { return string(r) }

// Is makes a refusal match [ErrRefused].
func (refusal) Is(target error) bool { return target == ErrRefused }

// refused gives an error with text that matches [ErrRefused].
func refused(text string) error { return refusal(text) }

// badReply gives the error for a reply resp that is not the ACK of op: text and the head of
// resp. It is a refusal when resp is a NACK of op.
func badReply(text string, op uint16, resp []byte) error {
	text = fmt.Sprintf("%s % x", text, head(resp))
	if _, ok := protocol.NACK(resp, op); ok {
		return refused(text)
	}
	return errors.New(text)
}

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
	timeout time.Duration

	pipeOK, noPipe bool
	etagLost       bool
	buzzUntil      time.Time
	sec2           bool
	renewing, lost bool
	keyBefore      []byte
	sent           uint64
	byteTime       time.Duration
}

// Open wraps a connected transport. With a key it authenticates first: the
// 2.x handshake, or SEC2 when a firmware 3.x display refuses it as claimed.
// Without a key it works only with a device that has encryption off.
// With a key and an unclaimed display, it returns the device and
// [ErrUnclaimed]: use the device only to claim it.
func Open(t Transport, key []byte) (*Device, error) {
	d := &Device{t: t, key: bytes.Clone(key)}
	if key != nil {
		s, err := d.authenticate()
		if err != nil {
			return nil, err
		}
		d.sess = s
	}
	if d.Unclaimed() {
		return d, ErrUnclaimed
	}
	return d, nil
}

// authenticate opens a session with d.key: the 2.x handshake, or SEC2 on a
// firmware 3.x display. It gives a nil session and no error for an unclaimed
// 3.x display.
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
	s, err := sec2Authenticate(d, d.key, d.fragMax())
	if s == nil {
		return nil, err
	}
	return s, err
}

// fragMax gives the SEC2 fragment size: the NotifyPayload of the link, or
// MaxFrame when the link has none, limited to 20 to 244.
func (d *Device) fragMax() int {
	if n, ok := d.t.(interface{ NotifyPayload() int }); ok {
		return sec2Frag(n.NotifyPayload())
	}
	return sec2Frag(d.t.MaxFrame())
}

// Close ends the session and the link.
func (d *Device) Close() error { return d.t.Close() }

// Encrypted reports whether a session (2.x or SEC2) is active.
func (d *Device) Encrypted() bool { return d.sess != nil }

// SEC2 reports whether the open session is one of firmware 3.x. The key proves it, but
// [Device.FirmwareVersion] has no proof: its reply is always plaintext.
func (d *Device) SEC2() bool { return d.sess != nil && d.sec2 }

// Unclaimed reports a firmware 3.x display that Open got a key for, but that
// is not claimed: it is open to all, and the key is not in use.
func (d *Device) Unclaimed() bool { return d.key != nil && d.sec2 && d.sess == nil }

// SetSessionTimeout sets the session lifetime (the security config's
// session_timeout_seconds). The device re-authenticates at 90% of it, earlier
// before an upload START (also when the estimated send does not fit in the time
// left), and at once after a lost session.
func (d *Device) SetSessionTimeout(t time.Duration) { d.timeout = t }

// drain drops the replies that wait. closed is true when the link is closed.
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

// BytesSent returns the number of bytes written to the transport since [Open],
// after encryption. The difference before and after a call, such as
// [Device.Update], is its cost.
func (d *Device) BytesSent() uint64 { return d.sent }

// write seals frame when a session is open and sends it. It fails for a frame
// above [Transport.MaxFrame], and with [ErrDisconnected] when the link drops.
func (d *Device) write(frame []byte, withResponse bool) error {
	if d.sess != nil {
		var err error
		if frame, err = d.sess.wrap(frame); err != nil {
			d.lost = d.lost || errors.Is(err, ErrSessionLost)
			return err
		}
	}
	if limit := d.t.MaxFrame(); len(frame) > limit {
		return fmt.Errorf("frame of %d bytes is above the link maximum of %d", len(frame), limit)
	}
	if err := d.t.Write(frame, withResponse); err != nil {
		return d.dropped(err)
	}
	d.sent += uint64(len(frame))
	return nil
}

// read gives the next reply in plaintext. It fails with [ErrTimeout],
// [ErrDisconnected], [ErrSessionLost], [ErrIntegrity], an auth error or a
// gate error.
func (d *Device) read(timeout time.Duration) ([]byte, error) { return d.readReply(nil, timeout) }

// answers reports whether reply belongs to the command frame: it repeats the
// opcode, or it is the FF FF of old firmware for a compressed upload START. A
// frame with no opcode takes every reply.
func answers(frame, reply []byte) bool {
	if len(frame) < 2 || len(reply) < 2 {
		return len(frame) < 2
	}
	oldRefusal := protocol.Code(frame) == protocol.CmdDirectWriteStart && protocol.IsCompressedFailure(reply)
	return reply[1] == frame[1] || oldRefusal
}

// readReply is [Device.read] for the command frame: it skips each reply that
// does not belong to it ([answers]).
func (d *Device) readReply(frame []byte, timeout time.Duration) ([]byte, error) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case raw, ok := <-d.t.Notifications():
			if !ok {
				return nil, ErrDisconnected
			}
			if reply, err := d.openReply(frame, raw); !errors.Is(err, errDiscard) {
				return reply, err
			}
		case <-timer.C:
			return nil, ErrTimeout
		}
	}
}

// openReply gives the plaintext of raw, a reply to frame. It gives errDiscard
// when raw does not count as that reply.
func (d *Device) openReply(frame, raw []byte) ([]byte, error) {
	if d.sess != nil && d.sess.isSealed(raw) {
		pt, err := d.sess.open(raw)
		if err == nil && !answers(frame, pt) {
			err = errDiscard
		}
		if !errors.Is(err, errDiscard) {
			d.lost = d.lost || errors.Is(err, ErrSessionLost)
		}
		return pt, cmp.Or(err, gateErr(pt))
	}
	mayComePlain := d.sess == nil || d.sess.acceptPlain(raw) || d.lateRefresh(raw)
	if !mayComePlain || !answers(frame, raw) {
		return nil, errDiscard
	}
	if err := d.plainErr(raw); err != nil {
		return nil, err
	}
	return raw, nil
}

// lateRefresh reports whether raw is a refresh result that firmware 2.x sent in plaintext,
// because its session ended in the refresh. The life counts 2 s less: the display rounds to 1 s.
func (d *Device) lateRefresh(raw []byte) bool {
	isResult := protocol.IsACK(raw, protocol.RespRefreshSuccess) || protocol.IsACK(raw, protocol.RespRefreshTimeout)
	mayBeLate := !d.sec2 && d.timeout > 0 && isResult
	return mayBeLate && time.Since(d.sess.since()) >= d.timeout-2*time.Second
}

// plainErr returns the error that the plaintext reply raw stands for, or nil.
// An auth refusal with a session open means that the display dropped it.
func (d *Device) plainErr(raw []byte) error {
	switch {
	case protocol.IsAuthRequired(raw) && d.sess != nil:
		d.lost = true
		return fmt.Errorf("%w: the display asks for the key again", ErrSessionLost)
	case protocol.IsAuthRequired(raw):
		return ErrAuthRequired
	case protocol.IsIntegrityFailure(raw) && protocol.Code(raw) != protocol.CmdAuthenticate:
		return fmt.Errorf("command 0x%04x: %w", protocol.Code(raw), ErrIntegrity)
	}
	return gateErr(raw)
}

var gateErrs = map[byte]error{
	protocol.GateClaimMode:   ErrClaimMode,
	protocol.GateClaimFirst:  ErrClaimFirst,
	protocol.GateQuarantined: ErrQuarantined,
}

// gateErr returns the error for a gate refusal [FF][cmd][FD, FC or FB], or nil.
func gateErr(raw []byte) error {
	notGateRefusal := len(raw) != 3 || raw[0] != protocol.StatusNACK || gateErrs[raw[2]] == nil
	if notGateRefusal {
		return nil
	}
	return fmt.Errorf("command 0x%04x: %w", raw[1], gateErrs[raw[2]])
}

// roundTrip sends frame and gives its reply ([Device.readReply]). It renews an
// old session first.
func (d *Device) roundTrip(frame []byte, timeout time.Duration) ([]byte, error) {
	if err := d.renewFor(uploadMargin(frame), 0); err != nil {
		return nil, err
	}
	if d.drain() {
		return nil, ErrDisconnected
	}
	if err := d.write(frame, true); err != nil {
		return nil, err
	}
	return d.readReply(frame, timeout)
}

const (
	imageCanShow  = "the whole image went out, but the display did not answer, so it can show the new image"
	configCanHold = "the whole config went out, but the display did not answer, so it can hold the new config"
)

// lastFrame puts result before err, the error of one frame of a command, when
// that frame is the last one and the display did not answer it.
func lastFrame(err error, last bool, result string) error {
	unanswered := last && (err == ErrDisconnected || err == ErrTimeout)
	if unanswered {
		return fmt.Errorf("%s: %w", result, err)
	}
	return err
}

// dropped gives [ErrDisconnected] when the link closed after the write error
// err, else err after 1 s. It drops the replies that still wait.
func (d *Device) dropped(err error) error {
	for end := time.Now().Add(time.Second); time.Until(end) > 0; {
		if _, rerr := d.read(time.Until(end)); errors.Is(rerr, ErrDisconnected) {
			return ErrDisconnected
		}
	}
	return err
}

// renew authenticates again when the session is lost or near the end of its lifetime.
func (d *Device) renew() error { return d.renewFor(0, 0) }

// uploadMargin gives the session time that frame needs left: not 0 only for an upload start.
func uploadMargin(frame []byte) time.Duration {
	switch protocol.Code(frame) {
	case protocol.CmdDirectWriteStart, protocol.CmdPipeWriteStart:
		return uploadSessionMargin
	}
	return 0
}

// renewFor authenticates again when the session is lost, or has less time left than
// margin (at most half the life) or send (at most 90% of it). With no session it does nothing.
func (d *Device) renewFor(margin, send time.Duration) error {
	if d.sess == nil || d.renewing {
		return nil
	}
	life := cmp.Or(d.timeout, d.sess.lifetime())
	keep := min(life*9/10, life-max(min(margin, life/2), min(send, life*9/10)))
	sessionFresh := !d.lost && (life == 0 || time.Since(d.sess.since()) < keep)
	if sessionFresh {
		return nil
	}
	d.renewing = true
	defer func() { d.renewing = false }()
	sec2 := d.sec2
	s, err := d.authenticate()
	if d.keyBefore != nil && isKeyRefusal(err) {
		d.key, d.keyBefore = d.keyBefore, nil
		s, err = d.authenticate()
	}
	if err == nil && s == nil {
		err = errors.New("the display is no longer claimed")
	}
	if err != nil {
		d.sec2 = sec2
		return fmt.Errorf("re-authenticate: %w", err)
	}
	d.sess, d.lost, d.keyBefore = s, false, nil
	return nil
}

// expectACKReasons sends frame and expects the ACK of op. A NACK gives the
// text that reasons holds for its code ([nackErr]).
func (d *Device) expectACKReasons(frame []byte, op uint16, timeout time.Duration, reasons map[byte]string) error {
	resp, err := d.roundTrip(frame, timeout)
	if err != nil {
		return err
	}
	if code, ok := protocol.NACK(resp, op); ok {
		return nackErr(op, code, reasons)
	}
	if !protocol.IsACK(resp, op) {
		return fmt.Errorf("command 0x%04x: unexpected reply % x", op, head(resp))
	}
	return nil
}

// FirmwareVersion reads 0x0043. It works before authentication.
func (d *Device) FirmwareVersion() (payload.FirmwareVersion, error) {
	resp, err := d.roundTrip(protocol.Frame(protocol.CmdFirmwareVersion), ackTimeout)
	if err != nil {
		return payload.FirmwareVersion{}, err
	}
	if _, no := protocol.NACK(resp, protocol.CmdFirmwareVersion); no {
		return payload.FirmwareVersion{}, badReply("read firmware version refused:", protocol.CmdFirmwareVersion, resp)
	}
	return payload.ParseFirmwareVersion(resp)
}

// ReadConfig reads the raw TLV config (0x0040), reassembled. When the config
// has a security block, it also sets the session timeout from it ([Device.SetSessionTimeout]).
// When a part of the reply does not arrive, it reads the config again, up to 2 times.
// A display with no config gives [ErrNoConfig].
// It fails when [Transport.MaxFrame] is below the reply frame of 100 bytes, more in a session.
func (d *Device) ReadConfig() ([]byte, error) {
	need := configReadFrame
	if d.sess != nil {
		need += d.sess.overhead() - 1
	}
	if limit := d.t.MaxFrame(); limit < need {
		return nil, fmt.Errorf("a config read needs a link frame of %d bytes and this link carries %d: the ATT MTU is too small", need, limit)
	}
	raw, err := d.readConfigOnce()
	for range configRetries {
		if !errors.Is(err, errConfigPart) {
			break
		}
		d.skipReplies()
		if again, aerr := d.readConfigOnce(); !errors.Is(aerr, errConfigPart) {
			raw, err = again, aerr
		}
	}
	if err != nil {
		return nil, err
	}
	d.useSessionTime(raw)
	return raw, nil
}

// useSessionTime takes the session time that the config raw holds, if any. A SEC2 session has
// the time that its handshake gave.
func (d *Device) useSessionTime(raw []byte) {
	if d.sec2 {
		return
	}
	if c, err := config.Parse(raw, false); err == nil && c.Security != nil {
		d.SetSessionTimeout(time.Duration(c.Security.SessionTimeoutSeconds) * time.Second)
	}
}

var errConfigPart = errors.New("a part of the config did not arrive")

// readConfigOnce sends one config read and joins its reply. The error wraps
// errConfigPart when a second read can help.
func (d *Device) readConfigOnce() ([]byte, error) {
	resp, err := d.roundTrip(protocol.Frame(protocol.CmdConfigRead), ackTimeout)
	if err != nil {
		return nil, err
	}
	if code, ok := protocol.NACK(resp, protocol.CmdConfigRead); ok && code == 0 {
		return nil, ErrNoConfig
	}
	var r protocol.ConfigReader
	end := time.Now().Add(configReadLimit)
	for {
		done, err := r.Add(resp)
		if done {
			return r.Bytes(), nil
		}
		if err != nil {
			if _, ok := protocol.NACK(resp, protocol.CmdConfigRead); ok {
				return nil, refused(err.Error())
			}
			return nil, fmt.Errorf("%w: %w", errConfigPart, err)
		}
		if resp, err = d.read(min(ackTimeout, time.Until(end))); errors.Is(err, ErrTimeout) {
			return nil, fmt.Errorf("%w: %w", errConfigPart, err)
		} else if err != nil {
			return nil, err
		}
	}
}

// skipReplies drops the rest of a reply: it returns when the link is quiet.
func (d *Device) skipReplies() {
	for range 256 {
		if _, err := d.read(configQuiet); err != nil {
			return
		}
	}
}

// Config reads the config with [Device.ReadConfig] and parses it. It fails
// when the read fails or the config does not parse.
func (d *Device) Config() (*config.Config, error) {
	raw, err := d.ReadConfig()
	if err != nil {
		return nil, err
	}
	return config.Parse(raw, false)
}

// WriteConfig writes a raw TLV config (0x0041, then 0x0042 chunks).
// The next [Device.Update] sends the whole picture: a save can bring the boot screen.
// It fails above [config.MaxConfigSize] bytes, or when [Transport.MaxFrame] cannot carry the first frame.
// A firmware 2.x display ends the session when it saves the config, so the next command opens a new one.
func (d *Device) WriteConfig(data []byte) error {
	if len(data) > config.MaxConfigSize {
		return fmt.Errorf("a config of %d bytes is above the maximum of %d bytes", len(data), config.MaxConfigSize)
	}
	first, rest := protocol.ConfigWrite(data)
	if n := len(first) - 2; n > d.room() {
		return fmt.Errorf("a config write of %d bytes needs %d bytes in a frame and this link carries %d: the ATT MTU is too small", len(data), n, d.room())
	}
	defer d.configChanged()
	frames := append([][]byte{first}, rest...)
	for i, f := range frames {
		if d.drain() {
			return ErrDisconnected
		}
		if err := d.expectConfigACK(f, protocol.Code(f)); err != nil {
			return lastFrame(err, i == len(frames)-1, configCanHold)
		}
	}
	d.useSessionTime(data)
	return nil
}

// configChanged makes the next command open a new 2.x session, also after a lost reply: the new
// config can turn the encryption off, and the display then reads a sealed frame as plain bytes.
// The next Update sends the whole picture (ADR 11 item 5).
func (d *Device) configChanged() {
	d.etagLost = true
	if d.sess != nil && !d.sec2 {
		d.lost = true
	}
}

// head gives the opcode and the status byte of a reply, for an error text. The
// rest of a late reply can be a config part or a new key.
func head(reply []byte) []byte { return reply[:min(len(reply), 3)] }

// expectConfigACK sends a config frame and fails unless the reply is the ACK of op.
func (d *Device) expectConfigACK(frame []byte, op uint16) error {
	resp, err := d.roundTrip(frame, ackTimeout)
	if err != nil {
		return err
	}
	if code, ok := protocol.NACK(resp, op); ok {
		return refused(fmt.Sprintf("config write refused by device (0x%02x)", code))
	}
	if !protocol.IsACK(resp, op) {
		return fmt.Errorf("config write: unexpected reply % x", head(resp))
	}
	return nil
}

// ClearConfig erases the stored config (0x0045). A firmware 2.x display also turns its encryption
// off, so with a session the next command fails: close d and open the display again with no key.
func (d *Device) ClearConfig() error {
	defer d.configChanged()
	return d.expectACKReasons(protocol.Frame(protocol.CmdConfigClear), protocol.CmdConfigClear, ackTimeout, nil)
}

// ReadMSD reads the 16-byte manufacturer data record (0x0044).
func (d *Device) ReadMSD() ([]byte, error) {
	resp, err := d.roundTrip(protocol.Frame(protocol.CmdReadMSD), ackTimeout)
	if err != nil {
		return nil, err
	}
	if !protocol.IsACK(resp, protocol.CmdReadMSD) || len(resp) < 18 {
		return nil, badReply("read msd: unexpected reply", protocol.CmdReadMSD, resp)
	}
	return resp[2:18], nil
}

// ReadIdent reads the device identity (0x0046).
func (d *Device) ReadIdent() (payload.DeviceIdent, error) {
	resp, err := d.roundTrip(protocol.Frame(protocol.CmdReadIdent), ackTimeout)
	if err != nil {
		return payload.DeviceIdent{}, err
	}
	if _, no := protocol.NACK(resp, protocol.CmdReadIdent); no {
		return payload.DeviceIdent{}, badReply("read ident refused:", protocol.CmdReadIdent, resp)
	}
	return payload.ParseIdent(resp)
}

// Reboot resets the device. The link drops; that is success.
func (d *Device) Reboot() error { return d.fireAndForget(protocol.Frame(protocol.CmdReboot)) }

// DeepSleep puts the device to sleep. seconds > 0 sets a one-shot wake timer.
// The firmware raises a timer below 60 s to 60 s. A NACK means the device
// refused and is still awake.
func (d *Device) DeepSleep(seconds int) error {
	if seconds < 0 || seconds > 0xFFFF {
		return fmt.Errorf("deep sleep: %d seconds is not in 0 to 65535", seconds)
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

// fireAndForget sends frame and reads no reply. A link that drops at the write
// is success.
func (d *Device) fireAndForget(frame []byte) error {
	if err := d.renew(); err != nil {
		return err
	}
	if d.drain() {
		return ErrDisconnected
	}
	if err := d.write(frame, false); err != ErrDisconnected {
		return err
	}
	return nil
}

// fireAndForgetNACK sends frame and waits 2 s for a NACK of op. Silence or a
// link drop is success; a NACK gives the text that reasons holds for its code.
func (d *Device) fireAndForgetNACK(frame []byte, op uint16, reasons map[byte]string) error {
	if err := d.fireAndForget(frame); err != nil {
		return err
	}
	resp, err := d.readReply(frame, 2*time.Second)
	if errors.Is(err, ErrTimeout) || errors.Is(err, ErrDisconnected) {
		return nil
	}
	if err != nil {
		return err
	}
	if code, ok := protocol.NACK(resp, op); ok {
		return nackErr(op, code, reasons)
	}
	return nil
}

// nackErr gives the error for NACK code of op: the text in reasons, or a
// general refusal.
func nackErr(op uint16, code byte, reasons map[byte]string) error {
	if r, ok := reasons[code]; ok {
		return refused(r)
	}
	return refused(fmt.Sprintf("command 0x%04x refused (0x%02x)", op, code))
}

var (
	ledReasons = map[byte]string{
		0x01: "LED command refused: it is too short",
		0x02: "LED command refused: the display has no LED with that number",
	}
	ledStopReasons = map[byte]string{0x02: "LED stop refused: the pattern runs on another LED"}
	buzzerReasons  = map[byte]string{
		0x01: "buzzer command refused: it is too short",
		0x02: "buzzer command refused: the display has no buzzer with that number",
		0x03: "buzzer command refused: the buzzer has no drive pin in the config",
		0x04: "buzzer command refused: it holds no pattern",
		0x05: "buzzer command refused: a pattern is cut short, or the command is too long",
		0x06: "buzzer command refused: it has bytes after its last pattern",
		0x07: "buzzer command refused: this display has no buzzer",
	}
)

// LED starts an LED flash pattern (0x0073).
func (d *Device) LED(instance byte, cfg payload.LedFlashConfig) error {
	b, err := cfg.Bytes()
	if err != nil {
		return err
	}
	return d.expectACKReasons(protocol.Frame(protocol.CmdLEDActivate, []byte{instance}, b), protocol.CmdLEDActivate, 30*time.Second, ledReasons)
}

// LEDStop stops an LED pattern (0x0075).
func (d *Device) LEDStop(instance byte) error {
	return d.expectACKReasons(protocol.Frame(protocol.CmdLEDStop, []byte{instance}), protocol.CmdLEDStop, ackTimeout, ledStopReasons)
}

// BuzzerSteps gives the most steps of one pattern that a [Device.Buzzer] frame carries on this link.
// A session frame carries fewer. It is 0 when the link frame is too small for a step.
func (d *Device) BuzzerSteps() int {
	over := 0
	if d.sess != nil {
		over = protocol.EnvelopeOverhead - 2
	}
	return max(0, (min(d.t.MaxFrame(), protocol.DefaultMaxFrame)-over-6)/2)
}

// Buzzer plays a pattern (0x0077); it fails on a bad cfg or a display refusal.
// A later [Device.Send] or [Device.Update] waits until it ends, at most 30 s.
// [Device.StopBuzzer] ends it.
func (d *Device) Buzzer(instance byte, cfg payload.BuzzerActivateConfig) error {
	b, err := cfg.Bytes()
	if err != nil {
		return err
	}
	const limit = 30 * time.Second
	start := time.Now()
	if err := d.expectACKReasons(protocol.Frame(protocol.CmdBuzzer, []byte{instance}, b), protocol.CmdBuzzer, limit, buzzerReasons); err != nil {
		return err
	}
	d.buzzUntil = start.Add(min(cfg.MaxPlayTime(), limit))
	return nil
}

// StopBuzzer stops the melody of buzzer instance at once with a frame of one
// empty pattern. It reads the reply for at most 1 s.
func (d *Device) StopBuzzer(instance byte) error {
	stop, _ := payload.BuzzerActivateConfig{Patterns: []payload.BuzzerPattern{{}}}.Bytes()
	if err := d.expectACKReasons(protocol.Frame(protocol.CmdBuzzer, []byte{instance}, stop), protocol.CmdBuzzer, time.Second, buzzerReasons); err != nil {
		return err
	}
	d.buzzUntil = time.Time{}
	return nil
}

// waitBuzzer waits until the last melody of d ends, so that a refresh does
// not hold its note. A link drop ends the wait with [ErrDisconnected].
func (d *Device) waitBuzzer() error {
	wait := time.Until(d.buzzUntil)
	if wait <= 0 {
		return nil
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			return nil
		case _, ok := <-d.t.Notifications():
			if !ok {
				return ErrDisconnected
			}
		}
	}
}

// Raw sends one plaintext frame (sealed if a session is active) and returns
// the reply with its opcode. With wait=0 it does not read.
func (d *Device) Raw(frame []byte, wait time.Duration) ([]byte, error) {
	if wait == 0 {
		return nil, d.fireAndForget(frame)
	}
	return d.roundTrip(frame, wait)
}
