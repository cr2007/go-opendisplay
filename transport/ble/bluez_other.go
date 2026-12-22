//go:build !linux

package ble

import (
	"context"

	"tinygo.org/x/bluetooth"
)

func watch(*Conn) func() { return func() {} }

func cancelConnect(bluetooth.Address) {}

// notify calls cb with each value of c.char. The function it returns
// unsubscribes. The stack of the system takes no context.
func notify(_ context.Context, c *Conn, cb func([]byte)) (func(), error) {
	if err := c.char.EnableNotifications(cb); err != nil {
		return nil, err
	}
	return func() { _ = c.char.EnableNotifications(nil) }, nil
}

func connected(bluetooth.Address) bool { return false }
