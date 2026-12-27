package opendisplay

import (
	"bytes"
	"errors"
	"fmt"
	"time"
)

const (
	cmdSecKey = 0x0057

	keyRotate        = 0x01
	keyRotateConfirm = 0x02
	keyUnclaim       = 0x03

	secKeyTimeout = 10 * time.Second
)

// secKey sends the SEC_KEY command sub with body and gives its reply. It fails
// with [ErrUnclaimed] on an unclaimed display, and needs a SEC2 session.
func (d *Device) secKey(sub byte, body ...byte) ([]byte, error) {
	if d.Unclaimed() {
		return nil, ErrUnclaimed
	}
	if _, ok := d.sess.(*sec2Session); !ok {
		return nil, errors.New("this needs a SEC2 session: a claimed firmware 3.x display and its key")
	}
	resp, err := d.roundTrip(append([]byte{0x00, byte(cmdSecKey), sub}, body...), secKeyTimeout)
	switch {
	case err != nil:
		return nil, err
	case len(resp) == 4 && resp[0] == 0xFF && resp[1] == byte(cmdSecKey):
		return nil, &Sec2Error{Sub: resp[2], Code: resp[3]}
	case len(resp) < 3 || resp[0] != 0x00 || resp[1] != byte(cmdSecKey) || resp[2] != sub:
		return nil, fmt.Errorf("SEC_KEY: unexpected reply % x", head(resp))
	}
	return resp[3:], nil
}

// RotateKey replaces the device key with a new key from the display. ROTATE
// gives the new key; save stages it; only then does ROTATE_CONFIRM go out, as
// in py-opendisplay. A failed save sends no ROTATE_CONFIRM, so the display
// keeps the old key and the session. After ROTATE_CONFIRM the display drops
// the session, and the device opens a new one with the new key. If that
// fails, the staged key may be the one the display has: keep it. The device
// then tries again before the next command, and sends nothing until then.
// After a lost reply to ROTATE_CONFIRM it tries the new key, then the old one:
// an error then means that the display kept the old key, or that no session opened.
func (d *Device) RotateKey(save func(key []byte) error) error {
	// Step 1: Renew a session near its end, then hold renew off until the end.
	if err := d.renew(); err != nil {
		return err
	}
	d.renewing = true
	defer func() { d.renewing = false }()
	data, err := d.secKey(keyRotate)
	if err != nil {
		return err
	}
	if len(data) < 16 {
		return errors.New("SEC_KEY ROTATE: no 16-byte key in the reply")
	}
	kNew := data[:16]
	s := d.sess.(*sec2Session)
	kConf := sec2KDF(kNew, "OD2/k-conf", s.uid)
	tag := sec2KDF(kConf, "OD2/rotate-c", append(append([]byte(nil), s.uid...), s.sid...))
	if err := save(bytes.Clone(kNew)); err != nil {
		return fmt.Errorf("the new key is not safe on the disk, so the rotation stopped: %w", err)
	}
	_, err = d.secKey(keyRotateConfirm, tag...)
	if _, refused := errors.AsType[*Sec2Error](err); refused {
		return err
	}
	// Step 2: Open the new session, and keep the old one until it opens.
	kOld := d.key
	d.key, d.lost, d.renewing = kNew, true, false
	rerr := d.renew()
	keptOld := err != nil && isKeyRefusal(rerr)
	if keptOld {
		d.key = kOld
		return errors.Join(err, d.renew())
	}
	if rerr != nil {
		return errors.Join(err, fmt.Errorf("session with the new key: %w", rerr))
	}
	return nil
}

// isKeyRefusal reports whether the display refused the key of the client.
func isKeyRefusal(err error) bool {
	se, ok := errors.AsType[*Sec2Error](err)
	return ok && se.Code == 0x07
}

// Unclaim removes the device key. The display is then unclaimed and open to all.
// After an error the display can be unclaimed, so the next command opens a new session first.
func (d *Device) Unclaim() error {
	if _, err := d.secKey(keyUnclaim, 0xA5, 0x5A); err != nil {
		if d.sess != nil && d.sec2 {
			d.lost = true
		}
		return err
	}
	d.sess, d.key = nil, nil
	return nil
}
