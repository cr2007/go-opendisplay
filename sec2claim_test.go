package opendisplay

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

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
	v := readJSON[claimVectors](t, "testdata/sec2_vectors.json")
	if len(v.Claim) == 0 {
		t.Fatal("no claim vectors")
	}
	return &v
}

// step adds the frames h2d that the client must write, and the replies d2h
// that follow the last one.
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
		// Step 1: Confirm; the key must be saved before CONFIRM.
		saved := false
		save := func(k []byte) error {
			if next := rw.writes[rw.n]; next[4:6] != "03" {
				t.Fatalf("frag_max %d: save after frame %d; the next frame %s is not CONFIRM", c.FragMax, rw.n, next[:8])
			}
			saved = bytes.Equal(k, unhex(t, c.Inputs.KNew))
			return nil
		}
		s, err := cl.confirm(t.Context(), c.Display, save)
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

func TestSec2ClaimNegativeClient(t *testing.T) {
	v := loadClaimVectors(t)
	c := v.Claim[3]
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
		if _, err := cl.confirm(t.Context(), typed, noSave); !errors.Is(err, ErrClaimCode) || rw.n != len(rw.writes) {
			t.Errorf("code %q: %v, %d of %d frames", typed, err, rw.n, len(rw.writes))
		}
		rw.step(abortStep, abortStep)
		if _, err := cl.confirm(t.Context(), c.Display, noSave); !errors.Is(err, ErrClaimCode) {
			t.Errorf("the right code after %q: %v; want a refusal, because the claim was aborted", typed, err)
		}
	}
}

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
	if _, err := cl.confirm(t.Context(), c.Display, func([]byte) error { return disk }); !errors.Is(err, disk) || rw.n != len(rw.writes) {
		t.Fatalf("%v, %d of %d frames (want BEGIN, NONCE, ABORT)", err, rw.n, len(rw.writes))
	}
}

func TestSec2ClaimBadDevicePoint(t *testing.T) {
	c := loadClaimVectors(t).Claim[2]
	body := unhex(t, c.Messages["BEGIN"].D2H[0])[4:]
	body[64] ^= 1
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

func TestBeginClaimRefuses2x(t *testing.T) {
	fw := newFakeFW(t)
	d := openFake(t, fw)
	start := time.Now()
	_, err := d.BeginClaim()
	notFastRefusal := err == nil || !strings.Contains(err.Error(), "firmware 3.x") || time.Since(start) > time.Second
	if notFastRefusal {
		t.Fatalf("got %v after %v", err, time.Since(start))
	}
}

func TestBeginClaimStopsAfterARefusedBegin(t *testing.T) {
	l := &noAuthLink{fakeFW: sec2Fake(t, bytes.Repeat([]byte{7}, 16), secClaimed)}
	d, err := Open(l, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.BeginClaim(); err == nil {
		t.Fatal("a claimed display was claimed again")
	}
	if last := l.frames[len(l.frames)-1]; !bytes.Equal(last[:3], []byte{0x00, 0x55, claimAbort}) {
		t.Fatalf("the last frame is % x, want ABORT", last)
	}
	for _, f := range l.frames {
		if bytes.Equal(f[:3], []byte{0x00, 0x55, claimNonce}) {
			t.Fatal("NONCE went out after the display refused BEGIN")
		}
	}
}

func TestSec2ClaimLostReplyAborts(t *testing.T) {
	c := loadClaimVectors(t).Claim[0]
	for _, lost := range []string{"BEGIN", "NONCE"} {
		rw := &scriptRW{t: t}
		rw.step(c.Messages["BEGIN"].H2D, c.Messages["BEGIN"].D2H)
		if lost == "BEGIN" {
			rw.after[len(rw.after)-1] = nil
		} else {
			rw.step(c.Messages["NONCE"].H2D, nil)
		}
		rw.step(abortStep, abortStep)
		cl := &Claim{rw: rw, uid: unhex(t, c.Inputs.UID), fragMax: c.FragMax}
		err := cl.begin(claimKey(t, c.Inputs.Dc))
		if err == nil {
			err = cl.nonce(unhex(t, c.Inputs.Nc))
		}
		if !errors.Is(err, ErrTimeout) || rw.n != len(rw.writes) {
			t.Errorf("%s reply lost: %v, %d of %d frames", lost, err, rw.n, len(rw.writes))
		}
	}
}

func fastAccept(t *testing.T, window time.Duration) {
	t.Helper()
	poll, win := acceptPoll, acceptWindow
	acceptPoll, acceptWindow = time.Microsecond, window
	t.Cleanup(func() { acceptPoll, acceptWindow = poll, win })
}

func pendingClaim(t *testing.T, replies ...[]string) (*Claim, *scriptRW, string) {
	t.Helper()
	c := loadClaimVectors(t).Claim[0]
	rw := &scriptRW{t: t}
	rw.step(c.Messages["BEGIN"].H2D, c.Messages["BEGIN"].D2H)
	rw.step(c.Messages["NONCE"].H2D, c.Messages["NONCE"].D2H)
	for _, r := range replies {
		rw.step(c.Messages["CONFIRM"].H2D, r)
	}
	cl := &Claim{rw: rw, uid: unhex(t, c.Inputs.UID), fragMax: c.FragMax}
	if err := cl.begin(claimKey(t, c.Inputs.Dc)); err != nil {
		t.Fatal(err)
	}
	if err := cl.nonce(unhex(t, c.Inputs.Nc)); err != nil {
		t.Fatal(err)
	}
	return cl, rw, c.Display
}

func TestSec2ClaimAcceptPending(t *testing.T) {
	c := loadClaimVectors(t).Claim[0]
	pending := []string{"ff550310"}
	cl, rw, code := pendingClaim(t, pending, pending, c.Messages["CONFIRM"].D2H)
	fastAccept(t, acceptWindow)
	saves, holds := 0, 0
	cl.OnAcceptPending = func() { holds++ }
	s, err := cl.confirm(t.Context(), code, func([]byte) error { saves++; return nil })
	notClaimed := err != nil || s == nil || saves != 1 || holds != 1 || rw.n != len(rw.writes)
	if notClaimed {
		t.Fatalf("session %v, error %v, %d saves, %d prompts, %d of %d frames; want a session, one save, one prompt, three CONFIRM", s != nil, err, saves, holds, rw.n, len(rw.writes))
	}
}

func TestSec2ClaimAcceptWindowCloses(t *testing.T) {
	cl, rw, code := pendingClaim(t, []string{"ff550310"}, []string{"ff550302"})
	fastAccept(t, acceptWindow)
	_, err := cl.confirm(t.Context(), code, func([]byte) error { return nil })
	var se *Sec2Error
	wrongTimeout := !errors.As(err, &se) || se.Code != 0x02 || !errors.Is(err, ErrAcceptTimeout) || rw.n != len(rw.writes)
	if wrongTimeout {
		t.Fatalf("got %v, %d of %d frames; want BAD_STATE and ErrAcceptTimeout", err, rw.n, len(rw.writes))
	}
}

func TestSec2ClaimAcceptDropIsNotTimeout(t *testing.T) {
	cl, _, code := pendingClaim(t, []string{"ff550310"}, nil)
	fastAccept(t, acceptWindow)
	_, err := cl.confirm(t.Context(), code, func([]byte) error { return nil })
	notUnknown := !errors.Is(err, ErrTimeout) || errors.Is(err, ErrAcceptTimeout) || !errors.Is(err, ErrClaimUnknown)
	if notUnknown {
		t.Fatalf("got %v; want ErrTimeout and ErrClaimUnknown, not ErrAcceptTimeout: the hold may have claimed the display", err)
	}
}

func TestSec2ClaimLostConfirmReplyIsUnknown(t *testing.T) {
	cl, _, code := pendingClaim(t, nil)
	_, err := cl.confirm(t.Context(), code, func([]byte) error { return nil })
	notUnknown := !errors.Is(err, ErrClaimUnknown) || !errors.Is(err, ErrTimeout) || errors.Is(err, ErrAcceptTimeout)
	if notUnknown {
		t.Fatalf("got %v; want ErrClaimUnknown and ErrTimeout: the display may have taken CONFIRM", err)
	}
}

func TestSec2ClaimDisplayDoesNotProveTheKey(t *testing.T) {
	reply := loadClaimVectors(t).Claim[0].Messages["CONFIRM"].D2H
	bad := unhex(t, reply[0])
	bad[4] ^= 1
	cl, _, code := pendingClaim(t, append([]string{hex.EncodeToString(bad)}, reply[1:]...))
	if s, err := cl.confirm(t.Context(), code, func([]byte) error { return nil }); err == nil || s != nil {
		t.Fatalf("got session %v, error %v; want an error: the display sent a wrong proof", s != nil, err)
	}
}

func TestSec2ClaimAcceptGivesUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cl, rw, code := pendingClaim(t, []string{"ff550310"})
		rw.step(abortStep, abortStep)
		fastAccept(t, 0)
		_, err := cl.confirm(t.Context(), code, func([]byte) error { return nil })
		var se *Sec2Error
		wrongAbort := !errors.As(err, &se) || se.Code != 0x10 || !errors.Is(err, ErrAcceptTimeout) || rw.n != len(rw.writes)
		if wrongAbort {
			t.Fatalf("got %v, %d of %d frames; want the pending error, ErrAcceptTimeout and ABORT", err, rw.n, len(rw.writes))
		}
	})
}

func TestSec2ErrorTexts(t *testing.T) {
	for _, code := range []byte{0x02, 0x0C, 0x0E, 0x0F, 0x10} {
		if s := (&Sec2Error{Sub: 3, Code: code}).Error(); strings.Contains(s, "error 0x") {
			t.Errorf("code 0x%02x has no text: %s", code, s)
		}
	}
}

func TestSec2ClaimCancelInWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cl, rw, code := pendingClaim(t, []string{"ff550310"})
		rw.step(abortStep, abortStep)
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(100*time.Millisecond, cancel)
		saves, start := 0, time.Now()
		_, err := cl.ConfirmContext(ctx, code, func([]byte) error { saves++; return nil })
		took := time.Since(start)
		wrongCancel := !errors.Is(err, context.Canceled) || errors.Is(err, ErrAcceptTimeout) || took >= acceptPoll
		notAborted := saves != 1 || rw.n != len(rw.writes) || strings.Contains(err.Error(), "may be claimed")
		if wrongCancel || notAborted {
			t.Fatalf("got %v after %v, %d saves, %d of %d frames; want context.Canceled in under %v, one save, ABORT last", err, took, saves, rw.n, len(rw.writes), acceptPoll)
		}
	})
}

func TestSec2ClaimCancelBeforeConfirm(t *testing.T) {
	cl, rw, code := pendingClaim(t)
	rw.step(abortStep, abortStep)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	noSave := func([]byte) error { t.Fatal("a cancelled claim reached save"); return nil }
	if _, err := cl.ConfirmContext(ctx, code, noSave); !errors.Is(err, context.Canceled) || rw.n != len(rw.writes) {
		t.Fatalf("got %v, %d of %d frames; want context.Canceled and ABORT", err, rw.n, len(rw.writes))
	}
}

// TestSec2ClaimCancelAbortRefused is a hold just before the cancel: the display
// is then claimed and refuses ABORT.
func TestSec2ClaimCancelAbortRefused(t *testing.T) {
	cl, rw, code := pendingClaim(t, []string{"ff550310"})
	rw.step(abortStep, []string{"ff55040b"})
	ctx, cancel := context.WithCancel(t.Context())
	cl.OnAcceptPending = cancel
	_, err := cl.ConfirmContext(ctx, code, func([]byte) error { return nil })
	se, refused := errors.AsType[*Sec2Error](err)
	wrongError := !errors.Is(err, context.Canceled) || !refused || se.Sub != claimAbort
	noNote := wrongError || !strings.Contains(err.Error(), "may be claimed")
	if noNote || rw.n != len(rw.writes) {
		t.Fatalf("got %v, %d of %d frames; want context.Canceled, the ABORT refusal and the saved key note", err, rw.n, len(rw.writes))
	}
}

func TestSec2ClaimCancelAfterSuccessReply(t *testing.T) {
	c := loadClaimVectors(t).Claim[0]
	cl, rw, code := pendingClaim(t, c.Messages["CONFIRM"].D2H)
	cl.d = &Device{}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cl.rw = cancelOnWrite{rw, cancel}
	key, err := cl.ConfirmContext(ctx, code, func([]byte) error { return nil })
	notClaimed := err != nil || key == nil || !cl.d.Encrypted()
	notRun := ctx.Err() == nil || rw.n != len(rw.writes)
	if notClaimed || notRun {
		t.Fatalf("got %v; want the claim to succeed", err)
	}
}

type cancelOnWrite struct {
	*scriptRW
	cancel func()
}

func (c cancelOnWrite) write(frame []byte, withResponse bool) error {
	c.cancel()
	return c.scriptRW.write(frame, withResponse)
}
