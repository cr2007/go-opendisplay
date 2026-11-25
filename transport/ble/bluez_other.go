//go:build !linux

package ble

// watch does nothing here: the connection handler in track reports a drop.
func watch(*Conn) func() { return func() {} }

func endDiscovery() {}

// notify uses the notifications of tinygo. The returned func ends them.
func notify(c *Conn, cb func([]byte)) (func(), error) {
	if err := c.char.EnableNotifications(cb); err != nil {
		return nil, err
	}
	return func() { _ = c.char.EnableNotifications(nil) }, nil
}
