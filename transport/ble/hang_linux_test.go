package ble

import (
	"bufio"
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

type fakeAdapter struct {
	hang    string
	release chan struct{}
}

func (f *fakeAdapter) wait(method string) *dbus.Error {
	if method == f.hang {
		<-f.release
	}
	return nil
}

func (f *fakeAdapter) SetDiscoveryFilter(map[string]dbus.Variant) *dbus.Error {
	return f.wait("SetDiscoveryFilter")
}

func (f *fakeAdapter) StartDiscovery() *dbus.Error { return f.wait("StartDiscovery") }

func (f *fakeAdapter) StopDiscovery() *dbus.Error { return f.wait("StopDiscovery") }

type fakeObjects struct{}

func (fakeObjects) GetManagedObjects() (map[dbus.ObjectPath]map[string]map[string]dbus.Variant, *dbus.Error) {
	return map[dbus.ObjectPath]map[string]map[string]dbus.Variant{}, nil
}

// privateBus starts a dbus-daemon for the test and returns its address.
func privateBus(t *testing.T) string {
	exe, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("no dbus-daemon")
	}
	cmd := exec.Command(exe, "--session", "--nofork", "--print-address", "--address=unix:dir="+t.TempDir())
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	addr, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(addr)
}

func busConn(t *testing.T, addr string) *dbus.Conn {
	c, err := dbus.Connect(addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestScanEndsWhenBlueZHangs(t *testing.T) {
	addr := privateBus(t)
	old := busTimeout
	busTimeout = 200 * time.Millisecond
	t.Cleanup(func() { busTimeout = old })
	for hang, scanFor := range map[string]time.Duration{
		"SetDiscoveryFilter": time.Minute,
		"StartDiscovery":     time.Minute,
		"StopDiscovery":      100 * time.Millisecond,
	} {
		t.Run(hang, func(t *testing.T) {
			f := &fakeAdapter{hang: hang, release: make(chan struct{})}
			defer close(f.release)
			bluez := busConn(t, addr)
			if _, err := bluez.RequestName("org.bluez", dbus.NameFlagDoNotQueue); err != nil {
				t.Fatal(err)
			}
			defer func() { _, _ = bluez.ReleaseName("org.bluez") }()
			if err := bluez.Export(f, adapterPath, "org.bluez.Adapter1"); err != nil {
				t.Fatal(err)
			}
			if err := bluez.Export(fakeObjects{}, "/", "org.freedesktop.DBus.ObjectManager"); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), scanFor)
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- scanBus(ctx, busConn(t, addr), func(Found) {}) }()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatalf("scan still waits on %s after 5 s", hang)
			}
		})
	}
}

func TestScanEndsWhenBusCloses(t *testing.T) {
	addr := privateBus(t)
	bluez := busConn(t, addr)
	if _, err := bluez.RequestName("org.bluez", dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	if err := bluez.Export(&fakeAdapter{}, adapterPath, "org.bluez.Adapter1"); err != nil {
		t.Fatal(err)
	}
	if err := bluez.Export(fakeObjects{}, "/", "org.freedesktop.DBus.ObjectManager"); err != nil {
		t.Fatal(err)
	}
	client := busConn(t, addr)
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- scanBus(context.Background(), client, func(Found) {})
	}()
	go func() {
		time.Sleep(200 * time.Millisecond)
		close(started)
		_ = client.Close()
	}()
	<-started
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("scan ended with no error after the bus closed")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("scan still runs 5 s after the bus closed")
	}
}

func TestScanEndsWhenBlueZRestarts(t *testing.T) {
	addr := privateBus(t)
	serve := func() *dbus.Conn {
		c := busConn(t, addr)
		if _, err := c.RequestName("org.bluez", dbus.NameFlagDoNotQueue); err != nil {
			t.Fatal(err)
		}
		if err := c.Export(&fakeAdapter{}, adapterPath, "org.bluez.Adapter1"); err != nil {
			t.Fatal(err)
		}
		if err := c.Export(fakeObjects{}, "/", "org.freedesktop.DBus.ObjectManager"); err != nil {
			t.Fatal(err)
		}
		return c
	}
	old := serve()
	done := make(chan error, 1)
	go func() { done <- scanBus(context.Background(), busConn(t, addr), func(Found) {}) }()
	time.Sleep(200 * time.Millisecond)
	_ = old.Close()
	serve()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("scan ended with no error after BlueZ restarted")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("scan still runs 5 s after BlueZ restarted")
	}
}
