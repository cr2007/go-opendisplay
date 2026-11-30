package opendisplay

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"

	"github.com/cr2007/go-opendisplay/internal/aesmode"
)

// The claim of an unclaimed firmware 3.x display (SECURITY_V2.md section 8;
// py-opendisplay sec2/claim.py). The display makes the device key K_dev and
// sends it wrapped. Both sides show the same 6-digit code; the user types the
// code that the display shows, and the client confirms only when it matches.

const (
	cmdSecClaim = 0x0055

	claimBegin   = 0x01
	claimNonce   = 0x02
	claimConfirm = 0x03
	claimAbort   = 0x04
	claimExit    = 0x05
)

// ErrClaimCode is returned when the typed code is not the code of this
// claim. The claim is then aborted: someone may be in the middle.
var ErrClaimCode = errors.New("opendisplay: the code does not match; the claim was aborted")

// Claim is a claim in progress. Confirm or Abort it.
type Claim struct {
	d       *Device
	rw      frameRW
	uid     []byte
	fragMax int

	priv       *ecdh.PrivateKey
	dflags     byte
	qc, qd, cd []byte
	tc, prk    []byte
	code       string // six digits
	kDev       []byte
}

// BeginClaim starts a claim on a display in claim mode: BEGIN, then NONCE.
// The display then shows a 6-digit code. Pass the code the user types to
// Confirm.
func (d *Device) BeginClaim() (*Claim, error) {
	// 2.x never answers SEC_STATUS; the plaintext version read tells at once.
	v, err := d.FirmwareVersion()
	if err != nil {
		return nil, err
	}
	if v.Major < 3 {
		return nil, fmt.Errorf("claim needs firmware 3.x; this display runs %d.%d", v.Major, v.Minor)
	}
	st, err := sec2Status(d)
	if err != nil {
		return nil, err
	}
	priv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	nc := make([]byte, 16)
	if _, err := rand.Read(nc); err != nil {
		return nil, err
	}
	c := &Claim{d: d, rw: d, uid: st[7:15], fragMax: sec2Frag(d.t.MaxFrame())}
	if err := c.begin(priv); err != nil {
		return nil, err
	}
	if err := c.nonce(nc); err != nil {
		return nil, err
	}
	return c, nil
}

// Confirm checks the typed code ("123 456" or "123456"), saves the new device
// key with save, and only then sends CONFIRM. Saved first, a lost reply never
// leaves a claimed display with a key that nobody holds; a key file for a
// display that stays unclaimed is harmless. A code that differs, or a failed
// save, aborts the claim. On success the device has a session with the key.
func (c *Claim) Confirm(typed string, save func(key []byte) error) ([]byte, error) {
	s, err := c.confirm(typed, save)
	if err != nil {
		return nil, err
	}
	c.d.sess, c.d.key, c.d.sec2 = s, c.kDev, true
	return c.kDev, nil
}

// Abort ends the claim; the display discards the key.
func (c *Claim) Abort() error {
	c.priv, c.prk, c.kDev = nil, nil, nil
	_, err := sec2Exchange(c.rw, byte(cmdSecClaim), claimAbort, nil, 0, c.fragMax)
	return err
}

// ExitClaimMode ends claim mode without a claim. The display reboots into
// normal mode and stays unclaimed.
func (d *Device) ExitClaimMode() error { return exitClaimMode(d, sec2Frag(d.t.MaxFrame())) }

func exitClaimMode(rw frameRW, fragMax int) error {
	_, err := sec2Exchange(rw, byte(cmdSecClaim), claimExit, nil, 0, fragMax)
	return err
}

// abort sends ABORT after a failed step and returns err.
func (c *Claim) abort(err error) error {
	_ = c.Abort() // err is the cause; a lost ABORT reply changes nothing
	return err
}

// begin sends Qc and receives dflags, Qd and the commitment Cd.
func (c *Claim) begin(priv *ecdh.PrivateKey) error {
	c.priv, c.qc = priv, priv.PublicKey().Bytes()[1:]
	reply, err := sec2Exchange(c.rw, byte(cmdSecClaim), claimBegin, append([]byte{sec2Version, byte(c.fragMax)}, c.qc...), 81, c.fragMax)
	if err != nil {
		return err
	}
	c.dflags, c.qd, c.cd = reply[0], reply[1:65], reply[65:81]
	if _, err := ecdh.P256().NewPublicKey(append([]byte{0x04}, c.qd...)); err != nil {
		return c.abort(fmt.Errorf("claim: the display sent a bad public key; the claim was aborted: %w", err))
	}
	return nil
}

// nonce reveals Nc and receives Nd and the wrapped key W. It checks the
// commitment, unwraps K_dev and computes the code.
func (c *Claim) nonce(nc []byte) error {
	reply, err := sec2Exchange(c.rw, byte(cmdSecClaim), claimNonce, nc, 44, c.fragMax)
	if err != nil {
		return err
	}
	nd, w := reply[:16], reply[16:44]
	if subtle.ConstantTimeCompare(c.cd, cmac(nd, []byte("OD2/commit"), c.uid, c.qd, c.qc)) != 1 {
		return c.abort(errors.New("claim: the display commitment does not match; someone may interfere. The claim was aborted"))
	}
	peer, _ := ecdh.P256().NewPublicKey(append([]byte{0x04}, c.qd...)) // begin checked it
	z, err := c.priv.ECDH(peer)
	if err != nil {
		return c.abort(err)
	}
	c.priv = nil
	c.tc = append([]byte("OD2/claim"), sec2Version, c.dflags)
	for _, p := range [][]byte{c.uid, c.qc, c.qd, nc, nd} {
		c.tc = append(c.tc, p...)
	}
	c.prk = cmac(make([]byte, 16), z)
	ccm, err := aesmode.NewCCM(sec2KDF(c.prk, "OD2/wrap", c.tc), 13, 12)
	if err != nil {
		return c.abort(err)
	}
	k, err := ccm.Open(make([]byte, 13), w, append([]byte("OD2/wrap"), c.uid...))
	if err != nil {
		return c.abort(errors.New("claim: the wrapped key does not open; someone may interfere. The claim was aborted"))
	}
	c.kDev = k
	raw := cmac(nc, []byte("OD2/code"), c.uid, c.qc, c.qd, nd)
	c.code = fmt.Sprintf("%06d", binary.BigEndian.Uint32(raw[12:16])%1_000_000)
	return nil
}

// confirm sends CONFIRM when typed is the code, and checks the device proof.
func (c *Claim) confirm(typed string, save func([]byte) error) (*sec2Session, error) {
	digits := strings.NewReplacer(" ", "", "-", "", ".", "").Replace(strings.TrimSpace(typed))
	if c.kDev == nil || subtle.ConstantTimeCompare([]byte(digits), []byte(c.code)) != 1 {
		return nil, c.abort(ErrClaimCode)
	}
	if err := save(bytes.Clone(c.kDev)); err != nil {
		return nil, c.abort(fmt.Errorf("claim: the new key was not saved; the claim was aborted: %w", err))
	}
	kConf := sec2KDF(c.kDev, "OD2/k-conf", c.uid)
	reply, err := sec2Exchange(c.rw, byte(cmdSecClaim), claimConfirm, sec2KDF(kConf, "OD2/claim-c", c.tc), 18, c.fragMax)
	if err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare(reply[:16], sec2KDF(kConf, "OD2/claim-d", c.tc)) != 1 {
		return nil, errors.New("claim: the display did not prove the new key; the claim is not confirmed")
	}
	s, err := sec2NewSession(c.prk, c.tc, c.uid, reply[16:18])
	c.prk = nil
	return s, err
}
