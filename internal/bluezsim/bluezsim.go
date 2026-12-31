//go:build linux

// Package bluezsim gives a fake BlueZ with one OpenDisplay display on a
// private D-Bus. A test then runs the real Bluetooth code, also of other
// processes, with no adapter.
package bluezsim

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/opendisplaytest"
	"github.com/cr2007/go-opendisplay/protocol"
)

// Address and Name are the identity of the fake display.
const (
	Address = "AA:BB:CC:DD:EE:01"
	Name    = "Fake"
)

const (
	hci     = dbus.ObjectPath("/org/bluez/hci0")
	device  = hci + "/dev_AA_BB_CC_DD_EE_01"
	service = device + "/service0001"
	char    = service + "/char0002"
)

// Sim is a fake BlueZ.
type Sim struct {
	// Bus is the DBUS_SYSTEM_BUS_ADDRESS of the clients.
	Bus     string
	Display *opendisplaytest.Display

	conn  *dbus.Conn
	mu    sync.Mutex
	hook  func(who uint32, method string) *dbus.Error
	logs  func(who uint32, event string)
	link  opendisplay.Transport
	msd   []byte
	mtu   uint16
	raw   bool
	bare  bool
	gone  bool
	pids  map[dbus.Sender]uint32
	scans map[dbus.Sender]bool
	busy  map[dbus.Sender]bool
	subs  map[dbus.Sender]bool
	left  map[dbus.Sender]bool
}

// Start runs a D-Bus daemon and a fake BlueZ with a display of cfg until the
// test ends. It skips the test when there is no dbus-daemon.
func Start(t testing.TB, cfg *config.Config) *Sim {
	// Step 1: start the bus and the fake display.
	t.Helper()
	s := &Sim{Bus: daemon(t), mtu: 256, msd: make([]byte, 14),
		pids: map[dbus.Sender]uint32{}, scans: map[dbus.Sender]bool{}, busy: map[dbus.Sender]bool{}, subs: map[dbus.Sender]bool{}, left: map[dbus.Sender]bool{}}
	var err error
	if s.Display, err = opendisplaytest.New(cfg); err != nil {
		t.Fatal(err)
	}
	if s.conn, err = dbus.Connect(s.Bus); err != nil {
		t.Fatal(err)
	}
	// Step 2: export the BlueZ objects.
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); _ = s.conn.Close() })
	for path, objs := range map[dbus.ObjectPath]map[string]any{
		"/":    {"org.freedesktop.DBus.ObjectManager": manager{s}},
		hci:    {"org.bluez.Adapter1": adapter{s}},
		device: {"org.bluez.Device1": dev{s}},
		char:   {"org.bluez.GattCharacteristic1": gatt{s}},
	} {
		objs["org.freedesktop.DBus.Properties"] = props{s, path}
		for iface, v := range objs {
			if err := s.conn.Export(v, path, iface); err != nil {
				t.Fatal(err)
			}
		}
	}
	// Step 3: follow clients and send adverts.
	if err := s.conn.AddMatchSignal(dbus.WithMatchInterface("org.freedesktop.DBus"), dbus.WithMatchMember("NameOwnerChanged")); err != nil {
		t.Fatal(err)
	}
	names := make(chan *dbus.Signal, 64)
	s.conn.Signal(names)
	go s.follow(names)
	go s.advertise(ctx)
	// Step 4: take the name org.bluez.
	if _, err := s.conn.RequestName("org.bluez", dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	return s
}

// daemon starts a private dbus-daemon for the test and gives its address.
// It skips the test when there is no dbus-daemon.
func daemon(t testing.TB) string {
	exe, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("no dbus-daemon")
	}
	dir, err := os.MkdirTemp("", "od")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	cmd := exec.Command(exe, "--session", "--nofork", "--print-address", "--address=unix:dir="+dir)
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

// Hook sets the function that runs before each adapter, device and GATT method,
// not before GetManagedObjects or Properties.Get. It can wait, or refuse the
// call with an error. who is the process ID of the client.
func (s *Sim) Hook(f func(who uint32, method string) *dbus.Error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hook = f
}

// Log sets the function that gets each event: scan, unscan, connect,
// disconnect, notify, unnotify, and gone for the end of a client.
func (s *Sim) Log(f func(who uint32, event string)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.logs = f
}

// drop closes the link, ends each notify session as BlueZ does, and reports
// both. s.mu is held.
func (s *Sim) drop() {
	if s.link == nil {
		return
	}
	_ = s.link.Close()
	s.link = nil
	for from := range s.subs {
		if s.logs != nil {
			s.logs(s.pid(from), "unnotify")
		}
	}
	clear(s.subs)
	s.changed(device, "org.bluez.Device1", map[string]dbus.Variant{
		"Connected": dbus.MakeVariant(false), "ServicesResolved": dbus.MakeVariant(false)})
}

// changed emits PropertiesChanged for the values v of iface at path.
func (s *Sim) changed(path dbus.ObjectPath, iface string, v map[string]dbus.Variant) {
	_ = s.conn.Emit(path, "org.freedesktop.DBus.Properties.PropertiesChanged", iface, v, []string{})
}

// do runs one call of a client: the hook, then the log and fn with s.mu held.
// A call of a client that has left the bus does nothing.
func (s *Sim) do(from dbus.Sender, method, event string, fn func()) *dbus.Error {
	s.mu.Lock()
	who, hook := s.pid(from), s.hook
	s.mu.Unlock()
	if hook != nil {
		if err := hook(who, method); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.left[from] {
		return dbus.NewError("org.bluez.Error.Failed", []any{"the client left"})
	}
	if s.logs != nil && event != "" {
		s.logs(who, event)
	}
	fn()
	return nil
}

// pid gives the process ID of a client, which stays known after its end. s.mu is held.
func (s *Sim) pid(from dbus.Sender) uint32 {
	if s.pids[from] == 0 {
		var n uint32
		_ = s.conn.BusObject().Call("org.freedesktop.DBus.GetConnectionUnixProcessID", 0, string(from)).Store(&n)
		s.pids[from] = n
	}
	return s.pids[from]
}

// follow ends the scan and the notifications of a client that leaves the bus.
// The link stays up, as BlueZ keeps it.
func (s *Sim) follow(names <-chan *dbus.Signal) {
	for n := range names {
		clientLeft := n.Name == "org.freedesktop.DBus.NameOwnerChanged" && len(n.Body) == 3 && n.Body[2] == ""
		if !clientLeft {
			continue
		}
		name, _ := n.Body[0].(string)
		from := dbus.Sender(name)
		s.mu.Lock()
		s.left[from] = true
		delete(s.subs, from)
		s.unscan(from)
		if s.pids[from] != 0 && s.logs != nil {
			s.logs(s.pids[from], "gone")
		}
		s.mu.Unlock()
	}
}

// unscan ends the scan of a client. The last one stops the discovery. s.mu is held.
func (s *Sim) unscan(from dbus.Sender) {
	if !s.scans[from] {
		return
	}
	delete(s.scans, from)
	delete(s.busy, from)
	if len(s.scans) == 0 {
		s.changed(hci, "org.bluez.Adapter1", map[string]dbus.Variant{"Discovering": dbus.MakeVariant(false)})
	}
}

// advertise reports the display every 20 ms while a client scans and no link is open.
// A removed device comes back at the first advert.
func (s *Sim) advertise(ctx context.Context) {
	for ctx.Err() == nil {
		time.Sleep(20 * time.Millisecond)
		s.mu.Lock()
		if len(s.scans) > 0 && s.link == nil {
			if s.gone {
				s.gone = false
				_ = s.conn.Emit("/", "org.freedesktop.DBus.ObjectManager.InterfacesAdded", device, map[string]map[string]dbus.Variant{"org.bluez.Device1": s.deviceProps()})
			}
			s.changed(device, "org.bluez.Device1", map[string]dbus.Variant{"RSSI": dbus.MakeVariant(int16(-50)), "ManufacturerData": s.advert()})
		}
		s.mu.Unlock()
	}
}

// advert gives the ManufacturerData property of the display.
func (s *Sim) advert() dbus.Variant {
	return dbus.MakeVariant(map[uint16]dbus.Variant{protocol.ManufacturerID: dbus.MakeVariant(s.msd)})
}

// StopScan reports the end of the discovery, as when BlueZ stops it while a
// client still scans.
func (s *Sim) StopScan() {
	s.changed(hci, "org.bluez.Adapter1", map[string]dbus.Variant{"Discovering": dbus.MakeVariant(false)})
}

// Unresolved makes BlueZ never resolve the services of the display.
func (s *Sim) Unresolved() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.raw = true
}

// NoCharacteristic makes the display service hold no characteristic.
func (s *Sim) NoCharacteristic() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bare = true
}

// Remove drops the link and removes the device object, as BlueZ does at a
// RemoveDevice call. A call on the device then fails as on BlueZ, until a scan
// sees the display again. The new object resolves its services.
func (s *Sim) Remove() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.drop()
	s.gone, s.raw = true, false
	_ = s.conn.Emit("/", "org.freedesktop.DBus.ObjectManager.InterfacesRemoved", device, []string{"org.bluez.Device1"})
}

const rebootFlag = 0x02

// Reboot restarts the display: the link drops, the etag is gone, and the advert
// has the reboot flag until the next connect.
func (s *Sim) Reboot() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.drop()
	_ = s.Display.Connect().Write(protocol.Frame(protocol.CmdReboot), true)
	s.msd[13] |= rebootFlag
}

// missing gives the libdbus error of a call on path while the device is
// removed, or nil. It takes s.mu.
func (s *Sim) missing(path dbus.ObjectPath, method, sig, iface string) *dbus.Error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.gone || !strings.HasPrefix(string(path), string(device)) {
		return nil
	}
	text := fmt.Sprintf("Method %q with signature %q on interface %q doesn't exist\n", method, sig, iface)
	return dbus.NewError("org.freedesktop.DBus.Error.UnknownMethod", []any{text})
}

// SetMTU sets the ATT MTU of the link, 256 at the start.
func (s *Sim) SetMTU(mtu uint16) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mtu = mtu
}

// objects gives the BlueZ object tree. The GATT objects exist only while a link is open.
// It takes s.mu.
func (s *Sim) objects() map[dbus.ObjectPath]map[string]map[string]dbus.Variant {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := map[dbus.ObjectPath]map[string]map[string]dbus.Variant{
		hci:    {"org.bluez.Adapter1": {"Address": dbus.MakeVariant("AA:BB:CC:DD:EE:00"), "Powered": dbus.MakeVariant(true), "Discovering": dbus.MakeVariant(len(s.scans) > 0)}},
		device: {"org.bluez.Device1": s.deviceProps()},
	}
	if s.gone {
		delete(m, device)
	}
	if s.link != nil {
		m[service] = map[string]map[string]dbus.Variant{"org.bluez.GattService1": {"UUID": dbus.MakeVariant(protocol.ServiceUUID)}}
		m[char] = map[string]map[string]dbus.Variant{"org.bluez.GattCharacteristic1": {"UUID": dbus.MakeVariant(protocol.ServiceUUID), "MTU": dbus.MakeVariant(s.mtu)}}
	}
	if s.bare {
		delete(m, char)
	}
	return m
}

// deviceProps gives the Device1 properties of the display. s.mu is held.
func (s *Sim) deviceProps() map[string]dbus.Variant {
	return map[string]dbus.Variant{"Address": dbus.MakeVariant(Address), "AddressType": dbus.MakeVariant("public"), "Name": dbus.MakeVariant(Name),
		"Connected": dbus.MakeVariant(s.link != nil), "ServicesResolved": dbus.MakeVariant(s.link != nil && !s.raw), "UUIDs": dbus.MakeVariant([]string{protocol.ServiceUUID}), "ManufacturerData": s.advert()}
}

type manager struct{ s *Sim }

func (m manager) GetManagedObjects() (map[dbus.ObjectPath]map[string]map[string]dbus.Variant, *dbus.Error) {
	return m.s.objects(), nil
}

type props struct {
	s    *Sim
	path dbus.ObjectPath
}

// Get gives one property, or an UnknownObject error when it is absent.
func (p props) Get(iface, name string) (dbus.Variant, *dbus.Error) {
	if err := p.s.missing(p.path, "Get", "ss", "org.freedesktop.DBus.Properties"); err != nil {
		return dbus.Variant{}, err
	}
	v, ok := p.s.objects()[p.path][iface][name]
	if !ok {
		return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.UnknownObject", []any{"no " + iface + "." + name})
	}
	return v, nil
}

type adapter struct{ s *Sim }

func (a adapter) SetDiscoveryFilter(from dbus.Sender, _ map[string]dbus.Variant) *dbus.Error {
	return a.s.do(from, "SetDiscoveryFilter", "", func() {})
}

// StartDiscovery refuses a client that scans, or whose first call still waits,
// as BlueZ does (start_discovery, src/adapter.c).
func (a adapter) StartDiscovery(from dbus.Sender) *dbus.Error {
	a.s.mu.Lock()
	busy := a.s.busy[from]
	a.s.busy[from] = true
	a.s.mu.Unlock()
	if busy {
		return dbus.NewError("org.bluez.Error.InProgress", []any{"Operation already in progress"})
	}
	err := a.s.do(from, "StartDiscovery", "scan", func() { a.s.scans[from] = true })
	if err != nil {
		a.s.mu.Lock()
		delete(a.s.busy, from)
		a.s.mu.Unlock()
	}
	return err
}

func (a adapter) StopDiscovery(from dbus.Sender) *dbus.Error {
	return a.s.do(from, "StopDiscovery", "unscan", func() { a.s.unscan(from) })
}

type dev struct{ s *Sim }

// Connect opens a link to the fake display; a second client shares it.
func (d dev) Connect(from dbus.Sender) *dbus.Error {
	if err := d.s.missing(device, "Connect", "", "org.bluez.Device1"); err != nil {
		return err
	}
	return d.s.do(from, "Connect", "connect", func() {
		if d.s.link == nil {
			d.s.link = d.s.Display.Connect()
			go d.s.forward(d.s.link)
		}
		d.s.msd[13] &^= rebootFlag
		d.s.changed(device, "org.bluez.Device1", map[string]dbus.Variant{"Connected": dbus.MakeVariant(true), "ServicesResolved": dbus.MakeVariant(true)})
	})
}

func (d dev) Disconnect(from dbus.Sender) *dbus.Error {
	if err := d.s.missing(device, "Disconnect", "", "org.bluez.Device1"); err != nil {
		return err
	}
	return d.s.do(from, "Disconnect", "disconnect", d.s.drop)
}

// forward sends the notifications of l to subscribed clients.
// When l closes and is still the link, it drops the link.
func (s *Sim) forward(l opendisplay.Transport) {
	for b := range l.Notifications() {
		s.mu.Lock()
		if len(s.subs) > 0 {
			s.changed(char, "org.bluez.GattCharacteristic1", map[string]dbus.Variant{"Value": dbus.MakeVariant(b)})
		}
		s.mu.Unlock()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.link == l {
		s.drop()
	}
}

type gatt struct{ s *Sim }

// StartNotify subscribes from to the notifications. With no link it fails.
func (g gatt) StartNotify(from dbus.Sender) *dbus.Error {
	linked := true
	err := g.s.do(from, "StartNotify", "", func() {
		linked = g.s.link != nil
		if linked {
			g.s.subs[from] = true
			if g.s.logs != nil {
				g.s.logs(g.s.pid(from), "notify")
			}
		}
	})
	if err == nil && !linked {
		return dbus.NewError("org.bluez.Error.Failed", []any{"Not connected"})
	}
	return err
}

func (g gatt) StopNotify(from dbus.Sender) *dbus.Error {
	return g.s.do(from, "StopNotify", "unnotify", func() { delete(g.s.subs, from) })
}

// WriteValue writes frame to the display. A config write sets the reboot flag of the advert,
// as the firmware does. It fails when no link is open.
func (g gatt) WriteValue(from dbus.Sender, frame []byte, _ map[string]dbus.Variant) *dbus.Error {
	var l opendisplay.Transport
	err := g.s.do(from, "WriteValue", "", func() {
		l = g.s.link
		if op := protocol.Code(frame); op == protocol.CmdConfigWrite || op == protocol.CmdConfigChunk {
			g.s.msd[13] |= rebootFlag
		}
	})
	if err != nil {
		return err
	}
	if l == nil || l.Write(frame, true) != nil {
		return dbus.NewError("org.bluez.Error.Failed", []any{"Not connected"})
	}
	return nil
}

// HoldMTU makes BlueZ give no answer to a property read of the characteristic
// until release closes.
func (s *Sim) HoldMTU(release <-chan struct{}) error {
	return s.conn.Export(heldProps(release), char, "org.freedesktop.DBus.Properties")
}

type heldProps <-chan struct{}

// Get waits until h closes.
func (h heldProps) Get(string, string) (dbus.Variant, *dbus.Error) {
	<-h
	return dbus.MakeVariant(uint16(256)), nil
}

// Quit ends BlueZ with no signal for its devices, as a killed bluetoothd does.
func (s *Sim) Quit() { _ = s.conn.Close() }
