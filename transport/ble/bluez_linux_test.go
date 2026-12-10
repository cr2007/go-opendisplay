package ble

import (
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestDropped(t *testing.T) {
	const bluez = ":1.5"
	const path = dbus.ObjectPath("/org/bluez/hci0/dev_00_11_22_33_44_55")
	sig := func(p dbus.ObjectPath, name, iface string, changes map[string]dbus.Variant) *dbus.Signal {
		return &dbus.Signal{Sender: bluez, Path: p, Name: name, Body: []any{iface, changes, []string{}}}
	}
	const pc = "org.freedesktop.DBus.Properties.PropertiesChanged"
	off := map[string]dbus.Variant{"Connected": dbus.MakeVariant(false)}
	for _, tc := range []struct {
		name string
		s    *dbus.Signal
		want bool
	}{
		{"connected false", sig(path, pc, "org.bluez.Device1", off), true},
		{"connected true", sig(path, pc, "org.bluez.Device1", map[string]dbus.Variant{"Connected": dbus.MakeVariant(true)}), false},
		{"other property", sig(path, pc, "org.bluez.Device1", map[string]dbus.Variant{"RSSI": dbus.MakeVariant(int16(-50))}), false},
		{"other device", sig(path+"0", pc, "org.bluez.Device1", off), false},
		{"other interface", sig(path, pc, "org.bluez.GattCharacteristic1", off), false},
		{"other signal", sig(path, "org.freedesktop.DBus.ObjectManager.InterfacesAdded", "org.bluez.Device1", off), false},
		{"short body", &dbus.Signal{Sender: bluez, Path: path, Name: pc, Body: []any{"org.bluez.Device1"}}, false},
		{"nil", nil, false},
		{"other sender", &dbus.Signal{Sender: ":1.99", Path: path, Name: pc, Body: []any{"org.bluez.Device1", off, []string{}}}, false},
	} {
		if got := dropped(tc.s, path, bluez); got != tc.want {
			t.Errorf("%s: dropped = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestNotifyValue(t *testing.T) {
	const bluez = ":1.5"
	const path = dbus.ObjectPath("/org/bluez/hci0/dev_00_11_22_33_44_55/service000a/char000b")
	const pc = "org.freedesktop.DBus.Properties.PropertiesChanged"
	val := map[string]dbus.Variant{"Value": dbus.MakeVariant([]byte{0x00, 0x40, 0x01})}
	sig := func(p dbus.ObjectPath, iface string, changes map[string]dbus.Variant) *dbus.Signal {
		return &dbus.Signal{Sender: bluez, Path: p, Name: pc, Body: []any{iface, changes, []string{}}}
	}
	if v, ok := notifyValue(sig(path, "org.bluez.GattCharacteristic1", val), path, bluez); !ok || string(v) != "\x00\x40\x01" {
		t.Fatalf("value: % x, %v", v, ok)
	}
	for name, s := range map[string]*dbus.Signal{
		"other characteristic": sig(path+"0", "org.bluez.GattCharacteristic1", val),
		"other interface":      sig(path, "org.bluez.Device1", val),
		"no value":             sig(path, "org.bluez.GattCharacteristic1", map[string]dbus.Variant{"Notifying": dbus.MakeVariant(true)}),
		"other signal":         {Path: path, Name: "org.freedesktop.DBus.ObjectManager.InterfacesAdded", Body: []any{"org.bluez.GattCharacteristic1", val}},
		"short body":           {Path: path, Name: pc, Body: []any{"org.bluez.GattCharacteristic1"}},
		"nil":                  nil,
		"other sender":         {Sender: ":1.99", Path: path, Name: pc, Body: []any{"org.bluez.GattCharacteristic1", val, []string{}}},
	} {
		if v, ok := notifyValue(s, path, bluez); ok {
			t.Errorf("%s: got % x", name, v)
		}
	}
}
