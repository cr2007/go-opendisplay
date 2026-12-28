package ble

import (
	"bytes"
	"testing"

	"github.com/godbus/dbus/v5"
)

const (
	testBlueZ = ":1.5"
	testDev   = dbus.ObjectPath("/org/bluez/hci0/dev_AA_BB_CC_DD_EE_01")
)

func testProps(msd []byte, connected bool) map[string]dbus.Variant {
	return map[string]dbus.Variant{
		"Address":          dbus.MakeVariant("AA:BB:CC:DD:EE:01"),
		"AddressType":      dbus.MakeVariant("public"),
		"Name":             dbus.MakeVariant("OD000001"),
		"RSSI":             dbus.MakeVariant(int16(-60)),
		"Connected":        dbus.MakeVariant(connected),
		"ManufacturerData": dbus.MakeVariant(map[uint16]dbus.Variant{0x2446: dbus.MakeVariant(msd)}),
	}
}

func propsChanged(path dbus.ObjectPath, iface string, changes map[string]dbus.Variant) *dbus.Signal {
	return &dbus.Signal{Sender: testBlueZ, Path: path, Name: "org.freedesktop.DBus.Properties.PropertiesChanged",
		Body: []any{iface, changes, []string{}}}
}

func TestScanStateReportsOnlyAdverts(t *testing.T) {
	st := newScanState(testBlueZ)
	st.devices[testDev] = testProps([]byte{1}, false)

	f, ok, err := st.handle(propsChanged(testDev, "org.bluez.Device1", map[string]dbus.Variant{"Connected": dbus.MakeVariant(false)}))
	if ok || err != nil {
		t.Fatalf("Connected change: report %v %+v, err %v; want none", ok, f, err)
	}
	f, ok, _ = st.handle(propsChanged(testDev, "org.bluez.Device1", map[string]dbus.Variant{"RSSI": dbus.MakeVariant(int16(-50))}))
	notMergedLive := !ok || f.Cached || f.RSSI != -50 || !bytes.Equal(f.MSD, []byte{1})
	if notMergedLive {
		t.Fatalf("RSSI change: %v %+v; want a live report with the merged MSD", ok, f)
	}
	f, ok, _ = st.handle(propsChanged(testDev, "org.bluez.Device1", map[string]dbus.Variant{
		"ManufacturerData": dbus.MakeVariant(map[uint16]dbus.Variant{0x2446: dbus.MakeVariant([]byte{2})})}))
	notMergedMSD := !ok || !bytes.Equal(f.MSD, []byte{2}) || f.Address != "AA:BB:CC:DD:EE:01" || f.Name != "OD000001"
	if notMergedMSD {
		t.Fatalf("MSD change: %v %+v", ok, f)
	}
}

func TestScanStateIgnoresOtherSenders(t *testing.T) {
	st := newScanState(testBlueZ)
	st.devices[testDev] = testProps([]byte{1}, false)
	s := propsChanged(testDev, "org.bluez.Device1", map[string]dbus.Variant{"RSSI": dbus.MakeVariant(int16(-50))})
	s.Sender = ":1.99"
	if _, ok, _ := st.handle(s); ok {
		t.Fatal("a signal from another sender was reported")
	}
}

func TestScanStateNewDevice(t *testing.T) {
	st := newScanState(testBlueZ)
	s := &dbus.Signal{Sender: testBlueZ, Path: "/", Name: "org.freedesktop.DBus.ObjectManager.InterfacesAdded",
		Body: []any{testDev, map[string]map[string]dbus.Variant{"org.bluez.Device1": testProps([]byte{3}, false)}}}
	f, ok, err := st.handle(s)
	notNewLiveDevice := !ok || err != nil || f.Cached || !bytes.Equal(f.MSD, []byte{3})
	if notNewLiveDevice {
		t.Fatalf("new device: %v %+v %v", ok, f, err)
	}
	other := &dbus.Signal{Sender: testBlueZ, Path: "/", Name: "org.freedesktop.DBus.ObjectManager.InterfacesAdded",
		Body: []any{dbus.ObjectPath("/org/bluez/hci0/dev_AA_BB_CC_DD_EE_02"), map[string]map[string]dbus.Variant{
			"org.bluez.Device1": {"Address": dbus.MakeVariant("AA:BB:CC:DD:EE:02"), "AddressType": dbus.MakeVariant("random")}}}}
	if f, ok, _ := st.handle(other); ok {
		t.Fatalf("a device that is not an OpenDisplay was reported: %+v", f)
	}
}

func TestScanStateConnectedAtStart(t *testing.T) {
	st := newScanState(testBlueZ)
	got := st.start(map[dbus.ObjectPath]map[string]map[string]dbus.Variant{
		testDev:                                 {"org.bluez.Device1": testProps([]byte{4}, true)},
		"/org/bluez/hci0/dev_AA_BB_CC_DD_EE_03": {"org.bluez.Device1": testProps([]byte{5}, false)},
		"/org/bluez/hci1/dev_AA_BB_CC_DD_EE_04": {"org.bluez.Device1": testProps([]byte{6}, true)},
	})
	notOneCached := len(got) != 1 || !got[0].Cached || !bytes.Equal(got[0].MSD, []byte{4})
	if notOneCached {
		t.Fatalf("start: %+v; want one cached report of the connected display", got)
	}
	if len(st.devices) != 2 {
		t.Fatalf("%d known devices, want the 2 of hci0", len(st.devices))
	}
}

func TestScanStateAdapterStops(t *testing.T) {
	st := newScanState(testBlueZ)
	for _, c := range []map[string]dbus.Variant{
		{"Discovering": dbus.MakeVariant(false)},
		{"Powered": dbus.MakeVariant(false)},
	} {
		if _, _, err := st.handle(propsChanged(adapterPath, "org.bluez.Adapter1", c)); err == nil {
			t.Errorf("adapter change %v: no error", c)
		}
	}
	if _, _, err := st.handle(propsChanged(adapterPath, "org.bluez.Adapter1", map[string]dbus.Variant{"Discovering": dbus.MakeVariant(true)})); err != nil {
		t.Errorf("Discovering true: %v", err)
	}
}

func TestScanStateForgetsRemovedDevice(t *testing.T) {
	st := newScanState(testBlueZ)
	added := &dbus.Signal{Sender: testBlueZ, Path: "/", Name: "org.freedesktop.DBus.ObjectManager.InterfacesAdded",
		Body: []any{testDev, map[string]map[string]dbus.Variant{"org.bluez.Device1": testProps([]byte{3}, false)}}}
	removed := &dbus.Signal{Sender: testBlueZ, Path: "/", Name: "org.freedesktop.DBus.ObjectManager.InterfacesRemoved",
		Body: []any{testDev, []string{"org.freedesktop.DBus.Properties", "org.bluez.Device1"}}}
	for range 3 {
		_, _, _ = st.handle(added)
		if _, ok, err := st.handle(removed); ok || err != nil {
			t.Fatalf("removal: report %v, error %v", ok, err)
		}
	}
	if len(st.devices) != 0 {
		t.Fatalf("%d devices kept after BlueZ removed them", len(st.devices))
	}
}

func TestFoundNameHasNoTerminalControl(t *testing.T) {
	props := testProps([]byte{1, 2}, false)
	props["Name"] = dbus.MakeVariant("OD\x1b]52;c;aGk=\a\u202E")
	f, ok := foundFrom(props, false)
	if !ok || f.Name != "OD?]52;c;aGk=??" {
		t.Errorf("name %q, want the control characters replaced by ?", f.Name)
	}
}

func TestScanStateDeviceConnects(t *testing.T) {
	st := newScanState(testBlueZ)
	st.devices[testDev] = testProps([]byte{1}, false)
	up := map[string]dbus.Variant{"Connected": dbus.MakeVariant(true)}
	if f, ok, _ := st.handle(propsChanged(testDev, "org.bluez.Device1", up)); !ok || !f.Cached {
		t.Errorf("a new link: %v %+v; want a cached report", ok, f)
	}
	up["ManufacturerData"] = dbus.MakeVariant(map[uint16]dbus.Variant{0x2446: dbus.MakeVariant([]byte{2})})
	if f, ok, _ := st.handle(propsChanged(testDev, "org.bluez.Device1", up)); !ok || f.Cached {
		t.Errorf("a new link and an advert in one signal: %v %+v; want a live report", ok, f)
	}
}
