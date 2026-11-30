package opendisplay

import (
	"bytes"
	"crypto/ecdh"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// claimVectors are the V3_claim and V7_negative client cases of testdata/sec2_vectors.json.
type claimVectors struct {
	Claim []struct {
		FragMax int `json:"frag_max"`
		Inputs  struct {
			UID     string `json:"uid"`
			Dc      string `json:"dc"`
			Nc      string `json:"Nc"`
			KNew    string `json:"K_new"`
			Timeout int    `json:"session_timeout_s"`
		} `json:"inputs"`
		Qd       string `json:"Qd"`
		Code     string `json:"code"`
		Display  string `json:"code_display"`
		KH2D     string `json:"k_h2d"`
		KD2H     string `json:"k_d2h"`
		SID      string `json:"sid"`
		Messages map[string]struct {
			H2D []string `json:"h2d"`
			D2H []string `json:"d2h"`
		} `json:"messages"`
	} `json:"V3_claim"`
	Negative []struct {
		Case       string `json:"case"`
		Side       string `json:"side"`
		BeginReply string `json:"begin_reply"`
		NonceReply string `json:"nonce_reply"`
	} `json:"V7_negative"`
}

func loadClaimVectors(t *testing.T) *claimVectors {
	t.Helper()
	b, err := os.ReadFile("testdata/sec2_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v claimVectors
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Claim) == 0 {
		t.Fatal("no claim vectors")
	}
	return &v
}

// step expects the frames h2d and queues d2h after the last one.
func (s *scriptRW) step(h2d, d2h []string) {
	for i, f := range h2d {
		s.writes = append(s.writes, f)
		if i == len(h2d)-1 {
			s.after = append(s.after, d2h)
		} else {
			s.after = append(s.after, nil)
		}
	}
}

func hexFrags(cmd, sub byte, body []byte, fragMax int) []string {
	var out []string
	for _, f := range sec2Fragments(cmd, sub, body, fragMax) {
		out = append(out, hex.EncodeToString(f))
	}
	return out
}

func claimKey(t *testing.T, dc string) *ecdh.PrivateKey {
	t.Helper()
	priv, err := ecdh.P256().NewPrivateKey(unhex(t, dc))
	if err != nil {
		t.Fatal(err)
	}
	return priv
}

var abortStep = []string{"00550480"}

// The client sends BEGIN, NONCE and CONFIRM byte for byte, computes the
// code, unwraps K_dev and derives the session of every V3_claim vector.
func TestSec2ClaimVectors(t *testing.T) {
	for _, c := range loadClaimVectors(t).Claim {
		rw := &scriptRW{t: t}
		for _, m := range []string{"BEGIN", "NONCE", "CONFIRM"} {
			rw.step(c.Messages[m].H2D, c.Messages[m].D2H)
		}
		cl := &Claim{rw: rw, uid: unhex(t, c.Inputs.UID), fragMax: c.FragMax}
		if err := cl.begin(claimKey(t, c.Inputs.Dc)); err != nil {
			t.Fatalf("frag_max %d: begin: %v", c.FragMax, err)
		}
		if err := cl.nonce(unhex(t, c.Inputs.Nc)); err != nil {
			t.Fatalf("frag_max %d: nonce: %v", c.FragMax, err)
		}
		if cl.code != c.Code {
			t.Fatalf("frag_max %d: code %s, want %s", c.FragMax, cl.code, c.Code)
		}
		// The key must be saved before CONFIRM: once the display commits, a
		// lost reply or a failed save would leave a key that nobody holds.
		saved := false
		save := func(k []byte) error {
			if next := rw.writes[rw.n]; next[4:6] != "03" {
				t.Fatalf("frag_max %d: save after frame %d; the next frame %s is not CONFIRM", c.FragMax, rw.n, next[:8])
			}
			saved = bytes.Equal(k, unhex(t, c.Inputs.KNew))
			return nil
		}
		s, err := cl.confirm(c.Display, save) // as the display shows it, with a space
		if !saved && err == nil {
			t.Fatalf("frag_max %d: the new key was not saved", c.FragMax)
		}
		if err != nil {
			t.Fatalf("frag_max %d: confirm: %v", c.FragMax, err)
		}
		for _, k := range []struct {
			got  []byte
			want string
		}{{cl.kDev, c.Inputs.KNew}, {s.kH2D, c.KH2D}, {s.kD2H, c.KD2H}, {s.sid, c.SID}, {s.uid, c.Inputs.UID}} {
			if hex.EncodeToString(k.got) != k.want {
				t.Errorf("frag_max %d: %x, want %s", c.FragMax, k.got, k.want)
			}
		}
		if s.lifetime() != time.Duration(c.Inputs.Timeout)*time.Second {
			t.Errorf("frag_max %d: lifetime %v", c.FragMax, s.lifetime())
		}
		if rw.n != len(rw.writes) {
			t.Fatalf("frag_max %d: %d of %d frames sent", c.FragMax, rw.n, len(rw.writes))
		}
	}
}

// A device whose commitment or wrapped key fails gets ABORT, not CONFIRM.
func TestSec2ClaimNegativeClient(t *testing.T) {
	v := loadClaimVectors(t)
	c := v.Claim[3] // fresh claim mode (dflags 09), frag_max 20, as the negative cases
	n := 0
	for _, neg := range v.Negative {
		if neg.Side != "client" || neg.BeginReply == "" {
			continue
		}
		n++
		rw := &scriptRW{t: t}
		rw.step(c.Messages["BEGIN"].H2D, hexFrags(0x55, 1, unhex(t, neg.BeginReply), c.FragMax))
		rw.step(c.Messages["NONCE"].H2D, hexFrags(0x55, 2, unhex(t, neg.NonceReply), c.FragMax))
		rw.step(abortStep, abortStep)
		cl := &Claim{rw: rw, uid: unhex(t, c.Inputs.UID), fragMax: c.FragMax}
		if err := cl.begin(claimKey(t, c.Inputs.Dc)); err != nil {
			t.Fatalf("%s: begin: %v", neg.Case, err)
		}
		if err := cl.nonce(unhex(t, c.Inputs.Nc)); err == nil || cl.kDev != nil {
			t.Errorf("%s: no error, or a key kept", neg.Case)
		}
		if rw.n != len(rw.writes) {
			t.Errorf("%s: ABORT not sent", neg.Case)
		}
	}
	if n != 2 {
		t.Fatalf("%d client claim cases, want 2", n)
	}
}

// A typed code that differs is never sent: the claim is aborted.
func TestSec2ClaimWrongCode(t *testing.T) {
	c := loadClaimVectors(t).Claim[0]
	for _, typed := range []string{"508278", "5082790", "508a79", ""} {
		rw := &scriptRW{t: t}
		rw.step(c.Messages["BEGIN"].H2D, c.Messages["BEGIN"].D2H)
		rw.step(c.Messages["NONCE"].H2D, c.Messages["NONCE"].D2H)
		rw.step(abortStep, abortStep)
		cl := &Claim{rw: rw, uid: unhex(t, c.Inputs.UID), fragMax: c.FragMax}
		if err := cl.begin(claimKey(t, c.Inputs.Dc)); err != nil {
			t.Fatal(err)
		}
		if err := cl.nonce(unhex(t, c.Inputs.Nc)); err != nil {
			t.Fatal(err)
		}
		noSave := func([]byte) error { t.Fatal("a wrong code reached save"); return nil }
		if _, err := cl.confirm(typed, noSave); !errors.Is(err, ErrClaimCode) || rw.n != len(rw.writes) {
			t.Errorf("code %q: %v, %d of %d frames", typed, err, rw.n, len(rw.writes))
		}
	}
}

// A failed save aborts the claim: the display never gets CONFIRM.
func TestSec2ClaimSaveFailsAborts(t *testing.T) {
	c := loadClaimVectors(t).Claim[0]
	rw := &scriptRW{t: t}
	rw.step(c.Messages["BEGIN"].H2D, c.Messages["BEGIN"].D2H)
	rw.step(c.Messages["NONCE"].H2D, c.Messages["NONCE"].D2H)
	rw.step(abortStep, abortStep)
	cl := &Claim{rw: rw, uid: unhex(t, c.Inputs.UID), fragMax: c.FragMax}
	if err := cl.begin(claimKey(t, c.Inputs.Dc)); err != nil {
		t.Fatal(err)
	}
	if err := cl.nonce(unhex(t, c.Inputs.Nc)); err != nil {
		t.Fatal(err)
	}
	disk := errors.New("disk full")
	if _, err := cl.confirm(c.Display, func([]byte) error { return disk }); !errors.Is(err, disk) || rw.n != len(rw.writes) {
		t.Fatalf("%v, %d of %d frames (want BEGIN, NONCE, ABORT)", err, rw.n, len(rw.writes))
	}
}

// A device key that is not on the curve ends the claim at BEGIN.
func TestSec2ClaimBadDevicePoint(t *testing.T) {
	c := loadClaimVectors(t).Claim[2]
	body := unhex(t, c.Messages["BEGIN"].D2H[0])[4:]
	body[64] ^= 1 // the last byte of the Y of Qd
	rw := &scriptRW{t: t}
	rw.step(c.Messages["BEGIN"].H2D, hexFrags(0x55, 1, body, c.FragMax))
	rw.step(abortStep, abortStep)
	cl := &Claim{rw: rw, uid: unhex(t, c.Inputs.UID), fragMax: c.FragMax}
	if err := cl.begin(claimKey(t, c.Inputs.Dc)); err == nil || rw.n != len(rw.writes) {
		t.Fatalf("got %v, %d of %d frames; want an error and ABORT", err, rw.n, len(rw.writes))
	}
}

func TestSec2ExitClaimMode(t *testing.T) {
	c := loadClaimVectors(t).Claim[0]
	rw := &scriptRW{t: t}
	rw.step(c.Messages["EXIT"].H2D, c.Messages["EXIT"].D2H)
	if err := exitClaimMode(rw, c.FragMax); err != nil || rw.n != 1 {
		t.Fatalf("exit: %v", err)
	}
}

// A 2.x display does not answer SEC_STATUS. BeginClaim reads the firmware
// version first and stops at once, not after a timeout.
func TestBeginClaimRefuses2x(t *testing.T) {
	fw := newFakeFW(t) // 2.x; it fails the test on an unknown opcode such as 0x0054
	d := openFake(t, fw)
	start := time.Now()
	_, err := d.BeginClaim()
	if err == nil || !strings.Contains(err.Error(), "firmware 3.x") || time.Since(start) > time.Second {
		t.Fatalf("got %v after %v", err, time.Since(start))
	}
}
