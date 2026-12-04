//go:build !linux

package ble

import "tinygo.org/x/bluetooth"

func watch(*Conn) func() { return func() {} }

func endDiscovery() {}

func cancelConnect(bluetooth.Address) {}

func notify(c *Conn, cb func([]byte)) (func(), error) {
	if err := c.char.EnableNotifications(cb); err != nil {
		return nil, err
	}
	return func() { _ = c.char.EnableNotifications(nil) }, nil
}

func connected(bluetooth.Address) bool { return false }
