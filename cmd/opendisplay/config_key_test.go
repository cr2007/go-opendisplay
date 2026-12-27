package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/opendisplaytest"
	"github.com/cr2007/go-opendisplay/protocol"
)

type keyLink struct {
	opendisplay.Transport
	notes   chan []byte
	version []byte
	air     [][]byte
}

func (l *keyLink) Notifications() <-chan []byte { return l.notes }

func (l *keyLink) Write(frame []byte, response bool) error {
	l.air = append(l.air, bytes.Clone(frame))
	if protocol.Code(frame) == protocol.CmdFirmwareVersion && l.version != nil {
		l.notes <- l.version
		return nil
	}
	return l.Transport.Write(frame, response)
}

func claimedLink(t *testing.T, key []byte) *keyLink {
	t.Helper()
	on := fakeConfig()
	on.Security = &config.SecurityConfig{EncryptionEnabled: 1, EncryptionKey: config.EncryptionKey(key)}
	d, err := opendisplaytest.New(on)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.SetKey(key); err != nil {
		t.Fatal(err)
	}
	l := &keyLink{Transport: d.Connect(), notes: make(chan []byte, 64)}
	go func() {
		for n := range l.Transport.Notifications() {
			l.notes <- n
		}
	}()
	return l
}

func TestWriteConfigSendsNoKeyWithoutASession(t *testing.T) {
	_, _, _, _, _ = fakeShell(t)
	key := bytes.Repeat([]byte{0xA7}, 16)
	l := claimedLink(t, key)
	dev, err := opendisplay.Open(l, nil)
	if err != nil {
		t.Fatal(err)
	}
	file := fakeConfig()
	file.Security = &config.SecurityConfig{EncryptionEnabled: 1, EncryptionKey: config.EncryptionKey(key)}
	err = writeConfig(dev, file, false, true)
	if !errors.Is(err, opendisplay.ErrAuthRequired) {
		t.Errorf("error %v, want ErrAuthRequired: the display asked for a session", err)
	}
	for _, f := range l.air {
		if bytes.Contains(f, key[:4]) {
			t.Fatalf("the key went over the air in plaintext, in a frame with the command %#04x", protocol.Code(f))
		}
	}
}

func TestKeyWarningTrustsTheSessionNotTheVersion(t *testing.T) {
	_, _, _, _, errOut := fakeShell(t)
	key := bytes.Repeat([]byte{0xA7}, 16)
	l := claimedLink(t, key)
	dev, err := opendisplay.Open(l, key)
	if err != nil {
		t.Fatal(err)
	}
	l.version = append([]byte{0, 0x43, 2, 27, 40}, strings.Repeat("a", 40)+"\x01"...)
	if err := writeConfig(dev, fakeConfig(), false, false); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(errOut.String(), "delete the key file") {
		t.Errorf("stderr %q: a forged version made the CLI ask for a delete of a key that is in use", errOut)
	}
}
