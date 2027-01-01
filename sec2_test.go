package opendisplay

import (
	"bytes"
	"crypto/ecdh"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type sec2Vectors struct {
	KDF []struct {
		KIn       string `json:"k_in"`
		Label     string `json:"label"`
		Context   string `json:"context"`
		CMACInput string `json:"cmac_input"`
		Out       string `json:"out"`
	} `json:"V1_kdf"`
	Hierarchy []struct {
		KDev string `json:"k_dev"`
		UID  string `json:"uid"`
		KExt string `json:"k_ext"`
	} `json:"V2_key_hierarchy"`
	Auth []struct {
		FragMax int `json:"frag_max"`
		Inputs  struct {
			UID     string `json:"uid"`
			KDev    string `json:"k_dev"`
			Dc      string `json:"dc"`
			Nc      string `json:"Nc"`
			Timeout int    `json:"session_timeout_s"`
		} `json:"inputs"`
		KH2D     string `json:"k_h2d"`
		KD2H     string `json:"k_d2h"`
		SID      string `json:"sid"`
		Messages map[string]struct {
			H2D []string `json:"h2d"`
			D2H []string `json:"d2h"`
		} `json:"messages"`
	} `json:"V4_auth"`
	Records struct {
		KH2D string `json:"k_h2d"`
		KD2H string `json:"k_d2h"`
		H2D  []struct {
			Cmd     string `json:"cmd"`
			Payload string `json:"payload"`
			Frame   string `json:"frame"`
			Ctr     uint32 `json:"ctr"`
		} `json:"h2d"`
		D2H []struct {
			Name      string `json:"name"`
			Plaintext string `json:"plaintext"`
			Frame     string `json:"frame"`
			Ctr       uint32 `json:"ctr"`
		} `json:"d2h"`
		Rejected []struct {
			Direction string `json:"direction"`
			Frame     string `json:"frame"`
		} `json:"rejected_counters"`
	} `json:"V5_records"`
	Negative []struct {
		Case  string `json:"case"`
		Side  string `json:"side"`
		Frame string `json:"frame"`
	} `json:"V7_negative"`
}

func loadSec2Vectors(t *testing.T) *sec2Vectors {
	v := readJSON[sec2Vectors](t, "testdata/sec2_vectors.json")
	return &v
}

func TestSec2KDFVectors(t *testing.T) {
	v := loadSec2Vectors(t)
	if len(v.KDF) == 0 {
		t.Fatal("no KDF vectors")
	}
	for _, k := range v.KDF {
		ctx := unhex(t, k.Context)
		if got := sec2KDFInput(k.Label, ctx); hex.EncodeToString(got) != k.CMACInput {
			t.Errorf("%s/%d: input %x, want %s", k.Label, len(ctx), got, k.CMACInput)
		}
		if got := sec2KDF(unhex(t, k.KIn), k.Label, ctx); hex.EncodeToString(got) != k.Out {
			t.Errorf("%s/%d: out %x, want %s", k.Label, len(ctx), got, k.Out)
		}
	}
	for _, h := range v.Hierarchy {
		if got := sec2KDF(unhex(t, h.KDev), "OD2/k-ext", unhex(t, h.UID)); hex.EncodeToString(got) != h.KExt {
			t.Errorf("K_ext %x, want %s", got, h.KExt)
		}
	}
}

type scriptRW struct {
	t      *testing.T
	writes []string
	after  [][]string
	n      int
	queue  [][]byte
}

func (s *scriptRW) write(frame []byte, _ bool) error {
	s.t.Helper()
	if s.n >= len(s.writes) {
		s.t.Fatalf("unexpected write % x", frame)
	}
	if got := hex.EncodeToString(frame); got != s.writes[s.n] {
		s.t.Fatalf("write %d: %s, want %s", s.n, got, s.writes[s.n])
	}
	for _, r := range s.after[s.n] {
		s.queue = append(s.queue, unhex(s.t, r))
	}
	s.n++
	return nil
}

func (s *scriptRW) read(time.Duration) ([]byte, error) {
	if len(s.queue) == 0 {
		return nil, ErrTimeout
	}
	f := s.queue[0]
	s.queue = s.queue[1:]
	return f, nil
}

func (s *scriptRW) roundTrip(frame []byte, timeout time.Duration) ([]byte, error) {
	if err := s.write(frame, true); err != nil {
		return nil, err
	}
	return s.read(timeout)
}

func TestSec2HandshakeVectors(t *testing.T) {
	v := loadSec2Vectors(t)
	for _, a := range v.Auth {
		hello, finish := a.Messages["HELLO"], a.Messages["FINISH"]
		rw := &scriptRW{t: t}
		for i, f := range hello.H2D {
			rw.writes = append(rw.writes, f)
			if i == len(hello.H2D)-1 {
				rw.after = append(rw.after, hello.D2H)
			} else {
				rw.after = append(rw.after, nil)
			}
		}
		rw.writes = append(rw.writes, finish.H2D...)
		for i := range finish.H2D {
			if i == len(finish.H2D)-1 {
				rw.after = append(rw.after, finish.D2H)
			} else {
				rw.after = append(rw.after, nil)
			}
		}
		priv, err := ecdh.P256().NewPrivateKey(unhex(t, a.Inputs.Dc))
		if err != nil {
			t.Fatal(err)
		}
		s, err := sec2Handshake(rw, unhex(t, a.Inputs.KDev), unhex(t, a.Inputs.UID), a.FragMax, priv, unhex(t, a.Inputs.Nc))
		if err != nil {
			t.Fatalf("frag_max %d: %v", a.FragMax, err)
		}
		keysDiffer := hex.EncodeToString(s.kH2D) != a.KH2D || hex.EncodeToString(s.kD2H) != a.KD2H || hex.EncodeToString(s.sid) != a.SID
		if keysDiffer {
			t.Fatalf("frag_max %d: record keys differ", a.FragMax)
		}
		if s.lifetime() != time.Duration(a.Inputs.Timeout)*time.Second {
			t.Fatalf("session lifetime %v, want %d s", s.lifetime(), a.Inputs.Timeout)
		}
		if rw.n != len(rw.writes) {
			t.Fatalf("frag_max %d: %d of %d frames sent", a.FragMax, rw.n, len(rw.writes))
		}
	}
}

func TestSec2HandshakeBadDeviceProof(t *testing.T) {
	v := loadSec2Vectors(t)
	a := v.Auth[2]
	hello, finish := a.Messages["HELLO"], a.Messages["FINISH"]
	bad := append([]string(nil), finish.D2H...)
	b := unhex(t, bad[0])
	b[4] ^= 1
	bad[0] = hex.EncodeToString(b)
	rw := &scriptRW{t: t, writes: append(append([]string(nil), hello.H2D...), finish.H2D...)}
	for range hello.H2D[1:] {
		rw.after = append(rw.after, nil)
	}
	rw.after = append(rw.after, hello.D2H, bad)
	priv, _ := ecdh.P256().NewPrivateKey(unhex(t, a.Inputs.Dc))
	if _, err := sec2Handshake(rw, unhex(t, a.Inputs.KDev), unhex(t, a.Inputs.UID), a.FragMax, priv, unhex(t, a.Inputs.Nc)); err == nil {
		t.Fatal("a session with a forged device proof")
	}
}

func recordSession(t *testing.T, v *sec2Vectors) *sec2Session {
	t.Helper()
	s, err := newSec2Session(unhex(t, v.Records.KH2D), unhex(t, v.Records.KD2H), 0)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSec2RecordVectors(t *testing.T) {
	v := loadSec2Vectors(t)
	for _, r := range v.Records.H2D {
		s := recordSession(t, v)
		s.send = r.Ctr - 1
		got, err := s.wrap(append(unhex(t, r.Cmd), unhex(t, r.Payload)...))
		if err != nil || hex.EncodeToString(got) != r.Frame {
			t.Errorf("%s ctr %d: %x, %v; want %s", r.Cmd, r.Ctr, got, err, r.Frame)
		}
	}
	for _, r := range v.Records.D2H {
		s := recordSession(t, v)
		s.recv = r.Ctr - 1
		raw := unhex(t, r.Frame)
		if !s.isSealed(raw) {
			t.Fatalf("%s: not seen as sealed", r.Name)
		}
		got, err := s.open(raw)
		if err != nil || hex.EncodeToString(got) != r.Plaintext {
			t.Errorf("%s ctr %d: %x, %v; want %s", r.Name, r.Ctr, got, err, r.Plaintext)
		}
	}
	for _, r := range v.Records.Rejected {
		if r.Direction != "d2h" {
			continue
		}
		if _, err := recordSession(t, v).open(unhex(t, r.Frame)); !errors.Is(err, errDiscard) {
			t.Errorf("counter frame %s: %v, want a discard", r.Frame, err)
		}
	}
	for _, n := range v.Negative {
		if n.Side != "client" || n.Frame == "" {
			continue
		}
		s := recordSession(t, v)
		s.recv = 7
		if _, err := s.open(unhex(t, n.Frame)); !errors.Is(err, errDiscard) {
			t.Errorf("%s: %v, want a discard", n.Case, err)
		}
	}
}

func TestSec2PlaintextSet(t *testing.T) {
	s := recordSession(t, loadSec2Vectors(t))
	for _, op := range []byte{0x43, 0x44, 0x46, 0x50, 0x54, 0x55, 0x56} {
		f := []byte{0x00, op, 1, 2}
		if got, err := s.wrap(f); err != nil || !bytes.Equal(got, f) {
			t.Errorf("0x%02x sealed: %x, %v", op, got, err)
		}
	}
	if s.send != 0 {
		t.Fatalf("counter %d after plaintext commands", s.send)
	}
	wrongAccept := s.acceptPlain([]byte{0x00, 0x40, 0x01}) || !s.acceptPlain([]byte{0x00, 0x43, 2, 0}) || !s.acceptPlain([]byte{0x00, 0x40, 0xFE})
	if wrongAccept {
		t.Fatal("wrong plaintext acceptance")
	}
}

func TestSec2ThreeBadTagsEndSession(t *testing.T) {
	v := loadSec2Vectors(t)
	s := recordSession(t, v)
	bad := unhex(t, v.Records.D2H[0].Frame)
	bad[len(bad)-1] ^= 1
	for i := range 3 {
		s.recv = 0
		_, err := s.open(bad)
		if i < 2 && !errors.Is(err, errDiscard) {
			t.Fatalf("bad tag %d: %v, want a discard", i+1, err)
		}
		notEnded := i == 2 && (err == nil || errors.Is(err, errDiscard))
		if notEnded {
			t.Fatalf("third bad tag: %v, want the session to end", err)
		}
	}
}

func TestSec2GoodRecordResetsBadTags(t *testing.T) {
	v := loadSec2Vectors(t)
	s := recordSession(t, v)
	good := unhex(t, v.Records.D2H[0].Frame)
	bad := append([]byte(nil), good...)
	bad[len(bad)-1] ^= 1
	for i, f := range [][]byte{bad, good, bad, good, bad} {
		s.recv = 0
		if _, err := s.open(f); errors.Is(err, ErrSessionLost) {
			t.Fatalf("frame %d: %v, want the session to stay open", i+1, err)
		}
	}
}

type strayRW struct{ reads int }

func (s *strayRW) write([]byte, bool) error { return nil }

func (s *strayRW) read(timeout time.Duration) ([]byte, error) {
	if s.reads++; s.reads > 200 {
		return nil, errors.New("still reading after 10 s")
	}
	if timeout < 50*time.Millisecond {
		time.Sleep(max(timeout, 0))
		return nil, ErrTimeout
	}
	time.Sleep(50 * time.Millisecond)
	return []byte{0x00, 0x43, 0x02}, nil
}

func (s *strayRW) roundTrip(frame []byte, timeout time.Duration) ([]byte, error) {
	return s.read(timeout)
}

func TestSec2ExchangeStopsAtDeadline(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		_, err := sec2Exchange(&strayRW{}, byte(cmdSecAuth), 0x01, []byte{1}, 18, 20)
		if !errors.Is(err, ErrTimeout) {
			t.Fatalf("got %v, want ErrTimeout after %s of other frames", err, sec2AuthTimeout)
		}
	})
}

func TestSec2UsedUpSendCounterEndsSession(t *testing.T) {
	s := recordSession(t, loadSec2Vectors(t))
	s.send = sec2CtrMax - 1
	if _, err := s.wrap([]byte{0x00, 0x71}); err != nil {
		t.Fatalf("the last counter: %v", err)
	}
	if _, err := s.wrap([]byte{0x00, 0x71}); !errors.Is(err, ErrSessionLost) {
		t.Fatalf("after the last counter: %v, want ErrSessionLost", err)
	}
}

func TestSec2UnknownStateIsAnError(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 16)
	d := &Device{t: sec2Fake(t, key, 4), key: key, sec2: true}
	s, err := d.authenticate()
	noClearError := s != nil || err == nil || errors.Is(err, ErrUnclaimed) || !strings.Contains(err.Error(), "state 4")
	if noClearError {
		t.Fatalf("session %v, error %v; want an error that names state 4", s != nil, err)
	}
}
