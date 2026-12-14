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
	"time"

	"github.com/cr2007/go-opendisplay/internal/aesmode"
)

const (
	cmdSecClaim = 0x0055

	claimBegin   = 0x01
	claimNonce   = 0x02
	claimConfirm = 0x03
	claimAbort   = 0x04
	claimExit    = 0x05

	sec2AcceptPending = 0x10
)

var (
	acceptPoll   = 1500 * time.Millisecond
	acceptWindow = 65 * time.Second
)

// ErrClaimCode is returned when the typed code is not the code of this
// claim. The claim is then aborted: someone may be in the middle.
var ErrClaimCode = errors.New("opendisplay: the code does not match; the claim was aborted")

// ErrAcceptTimeout is returned by Confirm when a button claim ends with no
// accept hold. The display stays unclaimed and the saved key is not in use:
// claim it again.
var ErrAcceptTimeout = errors.New("opendisplay: the button was not held in time, so the display stays unclaimed; claim it again")

// Claim is a claim in progress. Confirm or Abort it.
type Claim struct {
	d       *Device
	rw      frameRW
	uid     []byte
	fragMax int

	// OnAcceptPending runs once when the display asks for the accept hold
	// of a button claim. Tell the user to hold the button of the display.
	OnAcceptPending func()

	priv       *ecdh.PrivateKey
	dflags     byte
	qc, qd, cd []byte
	tc, prk    []byte
	code       string
	kDev       []byte
}

// BeginClaim starts a claim on a display in claim mode: BEGIN, then NONCE.
// The display then shows a 6-digit code. Pass the code the user types to
// Confirm.
func (d *Device) BeginClaim() (*Claim, error) {
	// Step 1: Check the firmware and read the display ID.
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
	// Step 2: Make the key pair and the client nonce.
	priv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	nc := make([]byte, 16)
	if _, err := rand.Read(nc); err != nil {
		return nil, err
	}
	// Step 3: Send BEGIN and NONCE.
	c := &Claim{d: d, rw: d, uid: st[7:15], fragMax: d.fragMax()}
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
func (d *Device) ExitClaimMode() error { return exitClaimMode(d, d.fragMax()) }

// exitClaimMode sends the claim EXIT on rw ([Device.ExitClaimMode]).
func exitClaimMode(rw frameRW, fragMax int) error {
	_, err := sec2Exchange(rw, byte(cmdSecClaim), claimExit, nil, 0, fragMax)
	return err
}

// abort sends ABORT and gives err.
func (c *Claim) abort(err error) error {
	_ = c.Abort()
	return err
}

// begin sends BEGIN with the public key of priv and keeps the display key. A
// refusal or a bad display key aborts the claim.
func (c *Claim) begin(priv *ecdh.PrivateKey) error {
	c.priv, c.qc = priv, priv.PublicKey().Bytes()[1:]
	reply, err := sec2Exchange(c.rw, byte(cmdSecClaim), claimBegin, append([]byte{sec2Version, byte(c.fragMax)}, c.qc...), 81, c.fragMax)
	if err != nil {
		return c.abort(err)
	}
	c.dflags, c.qd, c.cd = reply[0], reply[1:65], reply[65:81]
	if _, err := ecdh.P256().NewPublicKey(append([]byte{0x04}, c.qd...)); err != nil {
		return c.abort(fmt.Errorf("claim: the display sent a bad public key; the claim was aborted: %w", err))
	}
	return nil
}

// nonce sends NONCE nc, opens the wrapped key and makes the code. A wrong
// commitment or a key that does not open aborts the claim.
func (c *Claim) nonce(nc []byte) error {
	// Step 1: Send NONCE and check the display commitment.
	reply, err := sec2Exchange(c.rw, byte(cmdSecClaim), claimNonce, nc, 44, c.fragMax)
	if err != nil {
		return c.abort(err)
	}
	nd, w := reply[:16], reply[16:44]
	if subtle.ConstantTimeCompare(c.cd, cmac(nd, []byte("OD2/commit"), c.uid, c.qd, c.qc)) != 1 {
		return c.abort(errors.New("claim: the display commitment does not match; someone may interfere. The claim was aborted"))
	}
	// Step 2: Derive the shared secret and open the wrapped key.
	peer, _ := ecdh.P256().NewPublicKey(append([]byte{0x04}, c.qd...))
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
	// Step 3: Make the code that the display shows.
	raw := cmac(nc, []byte("OD2/code"), c.uid, c.qc, c.qd, nd)
	c.code = fmt.Sprintf("%06d", binary.BigEndian.Uint32(raw[12:16])%1_000_000)
	return nil
}

// confirm saves the key with save, sends CONFIRM and gives the new session. A
// wrong code or a failed save aborts the claim.
func (c *Claim) confirm(typed string, save func([]byte) error) (*sec2Session, error) {
	digits := strings.NewReplacer(" ", "", "-", "", ".", "").Replace(strings.TrimSpace(typed))
	if c.kDev == nil || subtle.ConstantTimeCompare([]byte(digits), []byte(c.code)) != 1 {
		return nil, c.abort(ErrClaimCode)
	}
	if err := save(bytes.Clone(c.kDev)); err != nil {
		return nil, c.abort(fmt.Errorf("claim: the new key was not saved; the claim was aborted: %w", err))
	}
	kConf := sec2KDF(c.kDev, "OD2/k-conf", c.uid)
	reply, err := c.sendConfirm(sec2KDF(kConf, "OD2/claim-c", c.tc))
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

// sendConfirm sends CONFIRM and repeats it every acceptPoll while the display
// answers ACCEPT_PENDING, until the accept hold ends or acceptWindow is over.
func (c *Claim) sendConfirm(tag []byte) ([]byte, error) {
	deadline := time.Now().Add(acceptWindow)
	prompted := false
	for {
		reply, err := sec2Exchange(c.rw, byte(cmdSecClaim), claimConfirm, tag, 18, c.fragMax)
		se, refused := errors.AsType[*Sec2Error](err)
		switch {
		case refused && se.Code == sec2AcceptPending:
		case refused && prompted:
			return nil, fmt.Errorf("%w: %w", ErrAcceptTimeout, err)
		case err != nil && prompted:
			return nil, fmt.Errorf("claim: the accept hold did not finish: %w", err)
		default:
			return reply, err
		}
		if !time.Now().Before(deadline) {
			return nil, c.abort(fmt.Errorf("%w: %w", ErrAcceptTimeout, err))
		}
		if !prompted && c.OnAcceptPending != nil {
			c.OnAcceptPending()
		}
		prompted = true
		time.Sleep(acceptPoll)
	}
}
