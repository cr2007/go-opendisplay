# 8. BLE transport

- Status: accepted
- Date: 2026-12-04

## Context

`transport/ble` uses tinygo bluetooth v0.17.0. On Linux tinygo talks to BlueZ through godbus v5.1.0. The source lines below are from those versions. A change of either version means a check of each line named here.

## Decision

### Linux (BlueZ)

1. **Drop watch.** tinygo reports a disconnect only when this program starts it (`gap_linux.go:533-541`). So a reboot or a timeout of the display never closed the Conn. `watch` listens for the BlueZ `PropertiesChanged` signal that sets `Connected` to false on the device object, and closes the Conn. A read then returns `ErrDisconnected` at once, not after the 5 s reply timeout. The link can drop before the match rule is in place, so `watch` also checks the state after it adds the rule. It uses the shared `SystemBus` connection of tinygo (`adapter_linux.go:50`).
2. **Notifications in order.** tinygo hands godbus an unbuffered channel (`gattc_linux.go:260`). When the channel is not ready, godbus sends each signal from a new goroutine (`default_handler.go:320-337`). Under CPU load the notifications then arrive out of order, and the session refuses an older counter as a replay: 7 of 8 config reads failed at load 17. `notify` subscribes itself with a buffered channel and one reader goroutine. The shared connection gets the signals of every match rule (scan adverts too), so the buffer is large. The config reader still joins chunks by number (`TestConfigReaderReordered`), for other systems.
3. **Object paths.** The device object is the default adapter hci0 (`adapter_linux.go:15`) plus `dev_` and the MAC (`gap_linux.go:447`).
4. **Discovery races.** When another program ends its discovery, tinygo's Scan can return "scan was stopped unexpectedly" with no StopDiscovery call (`gap_linux.go:330-336`), and StopScan cannot help (`gap_linux.go:366-373`). Each later StartDiscovery then fails with "Operation already in progress". `endDiscovery` stopped the discovery of this program and read the `Discovering` property every 50 ms until it was false, for at most 1.5 s. Fixed waits made `info` take 20.5 s on average under scan stress, against 12.7 s with the property (4 runs each). The own Linux scan (item 12) replaced it: it stops its own session with `StopDiscovery` before it returns, also on an error. `scanRetry` scans again while the context runs, also when BlueZ refuses to start while the last discovery still ends (`btd_error_busy`). Calls in a row hit both.
5. **StopScan takes turns.** tinygo's StopScan closes a channel with no lock, and a second close panics. The two callers take turns, and only a stop that succeeds counts.
6. **Connect.** tinygo calls `Device1.Connect` and waits with no deadline; after an adapter power cycle BlueZ answered only after about 2 minutes. `connectWithin` gives the connect a deadline and then calls `cancelConnect`, which asks BlueZ for a Disconnect (5 s limit). A connect that succeeds after the deadline goes to `closeLate`. A connect that BlueZ aborts during the link setup is tried again: 4 attempts, 0.25 s apart, as bleak-retry-connector does for py-opendisplay.
7. **Shared link.** When BlueZ had the link before Connect, another program (for example `serve`) may use it. `Conn.shared` records this, and the CLI adds a hint to an error.
8. **Scan after a link.** A scan reports a connected device at once, so a test that waits for an advert closes the link first.
9. **Close waits for the link to drop.** BlueZ answers `Device1.Disconnect` only when the link is down, after its 2 s `DISCONNECT_TIMER` (`src/device.c:2088`). During that time a new `Device1.Connect` returns success at once, because the link is still up, and it does not stop the timer (`dev_connect`, `src/device.c:2779`). If `Close` returned early, a command started within 2 s would get a link that drops in the middle of the command. So each one-shot command pays about 2.4 s at the end (measured 2026-12-05); `serve` keeps the link and does not pay it.

### All systems

10. **One drop handler.** The adapter holds one connection handler, so one handler serves every Conn. `listenDrops` must run before the first connect: on Windows, tinygo copies the handler into each device at the connect (`gap_windows.go:600`). Other systems give each program its own link, so `connected` reports false there and `watch` does nothing.
11. **Never block the stack.** The stack reuses the notification buffer, so the client copies it. When the reader is stuck, the callback never blocks while it holds the lock.
12. **Own scan on Linux (2026-12-10).** tinygo `Adapter.Scan` (gap_linux.go) calls its callback for every `Device1` property change, such as `Connected` or `ServicesResolved`, with the cached `ManufacturerData` merged in. At scan start it also reports each connected device from `GetManagedObjects`. Such a report can hold advert data of any age; a press tracker then counts a press that did not happen (stillboard TLA+ model, ADR 11 item 12). On Linux `scanOnce` therefore reads the BlueZ signals itself, on a buffered channel: it reports a device on `InterfacesAdded`, or on a `PropertiesChanged` whose changed keys hold `ManufacturerData` or `RSSI`. BlueZ sends these only for a received advert. A connected display sends no adverts, so it comes once at scan start with `Found.Cached` set: `Find` still finds it, and a tracker skips it. An advert with the same data and RSSI as the one before gives no signal, so no new data is lost. The scan stops its own discovery session with one `StopDiscovery`; it does not wait for `Discovering` to go false, because another program can scan too. Other systems keep the tinygo scan.
13. **Scan on macOS and Windows (source only, not tested on hardware, 2026-12-10).** tinygo v0.17.0 scans on macOS with `AllowDuplicates: false` (`gap_darwin.go`). CoreBluetooth then joins all adverts of a display in one scan into one report, so a long `Scan` shows only the first advert, and a press tracker sees no later press. Poll `ReadMSD` on a held link, or run short scans one after the other. On Windows tinygo uses the WinRT advert watcher (`gap_windows.go`), which reports each received advert. Neither system is known to report the advert data of an earlier scan again, as BlueZ does.

## Consequences

- A link drop shows at once on Linux.
- After a change to the transport, run the whole hardware suite: the discovery races show only in calls back to back.
