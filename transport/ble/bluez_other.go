//go:build !linux

package ble

import "tinygo.org/x/bluetooth"

// watch does nothing here: the connection handler in track reports a drop.
func watch(*Conn) func() { return func() {} }

func endDiscovery() {}

// cancelConnect does nothing here.
func cancelConnect(bluetooth.Address) {}

// notify uses the notifications of tinygo. The returned func ends them.
func notify(c *Conn, cb func([]byte)) (func(), error) {
	if err := c.char.EnableNotifications(cb); err != nil {
		return nil, err
	}
	return func() { _ = c.char.EnableNotifications(nil) }, nil
}

// connected reports false here: other systems give each program its own link.
func connected(bluetooth.Address) bool { return false }
