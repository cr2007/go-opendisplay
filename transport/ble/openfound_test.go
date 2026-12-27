package ble

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	opendisplay "github.com/cr2007/go-opendisplay"
)

func fakeLink(t *testing.T, closes *int, shared bool, open error) {
	t.Helper()
	conn := &Conn{shared: shared, release: func() error { *closes++; return nil }}
	dial = func(context.Context, Found) (*Conn, error) { return conn, nil }
	openKeyFile = func(opendisplay.Transport, string, string) (*opendisplay.Device, bool, error) {
		return &opendisplay.Device{}, true, open
	}
	t.Cleanup(func() { dial, openKeyFile = connect, opendisplay.OpenKeyFile })
}

func TestOpenFoundClosesOnError(t *testing.T) {
	for _, want := range []error{opendisplay.ErrUnclaimed, errors.New("wrong key")} {
		closes := 0
		fakeLink(t, &closes, false, want)
		d, err := OpenFound(Found{Address: "AA:BB:CC:DD:EE:FF"}, "")
		notClosedWithError := d != nil || !errors.Is(err, want) || closes != 1
		if notClosedWithError {
			t.Errorf("error %v: device %v, err %v, %d closes; want nil, the error, 1 close", want, d, err, closes)
		}
	}
}

func TestClaimOpensWithANewKeyFile(t *testing.T) {
	closes := 0
	fakeLink(t, &closes, false, nil)
	openKeyFile = opendisplay.OpenKeyFile
	openPlain = func(opendisplay.Transport, []byte) (*opendisplay.Device, error) { return &opendisplay.Device{}, nil }
	t.Cleanup(func() { openPlain = opendisplay.Open })
	file := filepath.Join(t.TempDir(), "display.key")
	o, err := OpenWith(t.Context(), Found{}, OpenOptions{KeyPath: file, KeepUnclaimed: true})
	notKeptOpen := err != nil || o.Device == nil || closes != 0
	if notKeptOpen {
		t.Fatalf("claim with a key file that does not exist yet: %v, %d closes", err, closes)
	}
	if _, err := OpenWith(t.Context(), Found{}, OpenOptions{KeyPath: file}); !errors.Is(err, os.ErrNotExist) || closes != 1 {
		t.Fatalf("another command with a missing key file: %v, %d closes; want the error and 1 close", err, closes)
	}
}

func TestOpenWithAKeyReadsNoFile(t *testing.T) {
	closes := 0
	fakeLink(t, &closes, false, errors.New("the key file was read"))
	want := bytes.Repeat([]byte{7}, 16)
	openPlain = func(_ opendisplay.Transport, key []byte) (*opendisplay.Device, error) {
		if !bytes.Equal(key, want) {
			t.Errorf("open with the key %x, want %x", key, want)
		}
		return &opendisplay.Device{}, nil
	}
	t.Cleanup(func() { openPlain = opendisplay.Open })
	o, err := OpenWith(t.Context(), Found{}, OpenOptions{KeyPath: "/dev/fd/9", Key: want})
	if err != nil || o.Promoted {
		t.Fatalf("got %+v, %v; want an open with the key", o, err)
	}
}

func TestOpenFoundDialError(t *testing.T) {
	want := errors.New("no link")
	dial = func(context.Context, Found) (*Conn, error) { return nil, want }
	t.Cleanup(func() { dial = connect })
	if d, err := OpenFound(Found{}, ""); d != nil || !errors.Is(err, want) {
		t.Fatalf("device %v, err %v; want nil and the dial error", d, err)
	}
}

func TestOpenWithKeepsUnclaimedLink(t *testing.T) {
	closes := 0
	fakeLink(t, &closes, false, opendisplay.ErrUnclaimed)
	o, err := OpenWith(t.Context(), Found{}, OpenOptions{KeepUnclaimed: true})
	notPromotedLink := err != nil || o.Device == nil || o.Conn == nil || !o.Promoted || closes != 0
	if notPromotedLink {
		t.Fatalf("got %+v, err %v, %d closes; want a device, a link, Promoted, no error and no close", o, err, closes)
	}
}

func TestOpenWithConnectedSeesLinkBeforeKey(t *testing.T) {
	closes := 0
	fakeLink(t, &closes, true, errors.New("wrong key"))
	var seen *Conn
	called := false
	o, err := OpenWith(t.Context(), Found{}, OpenOptions{Connected: func(c *Conn) { seen, called = c, true }})
	notClosedAfterCallback := err == nil || !called || seen == nil || !seen.Shared() || closes != 1 || o.Device != nil || !o.Promoted
	if notClosedAfterCallback {
		t.Fatalf("got %+v, err %v, called %v, %d closes; want an error, the callback with the shared link, 1 close, no device", o, err, called, closes)
	}
}

func TestOpenWithChecksNamedTarget(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	keys := filepath.Join(home, ".config", "go-opendisplay", "keys")
	if err := os.MkdirAll(keys, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(keys, "000000000001.key"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	dialled := false
	dial = func(context.Context, Found) (*Conn, error) { dialled = true; return nil, errors.New("no link") }
	t.Cleanup(func() { dial = connect })
	f := Found{Address: "AA:BB:CC:DD:EE:FF"}
	if _, err := OpenWith(t.Context(), f, OpenOptions{Target: "kitchen"}); err == nil || dialled {
		t.Fatalf("name target without key: err %v, dialled %v; want a refusal and no connect", err, dialled)
	}
	if _, err := OpenWith(t.Context(), f, OpenOptions{Target: "kitchen", KeyPath: "x.key"}); err == nil || !dialled {
		t.Fatalf("name target with a key path: err %v, dialled %v; want the connect to run", err, dialled)
	}
	dialled = false
	if _, err := OpenWith(t.Context(), f, OpenOptions{Target: "kitchen", Key: make([]byte, 16)}); err == nil || !dialled {
		t.Fatalf("name target with a key: err %v, dialled %v; want the connect to run", err, dialled)
	}
}

func TestOpenWithChecksEmptyTarget(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := opendisplay.SaveKey(opendisplay.KeyPath("00:00:00:00:00:01"), make([]byte, 16)); err != nil {
		t.Fatal(err)
	}
	dialled := false
	dial = func(context.Context, Found) (*Conn, error) { dialled = true; return nil, errors.New("no link") }
	t.Cleanup(func() { dial = connect })
	f := Found{Address: "AA:BB:CC:DD:EE:FF"}
	if _, err := OpenWith(t.Context(), f, OpenOptions{}); err == nil || dialled {
		t.Fatalf("empty target without key: err %v, dialled %v; want a refusal and no connect", err, dialled)
	}
	if _, err := OpenFound(f, ""); err == nil || !dialled {
		t.Fatalf("OpenFound: err %v, dialled %v; want the connect to run", err, dialled)
	}
}
