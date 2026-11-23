//go:build !linux

package ble

// watch does nothing here: the connection handler in track reports a drop.
func watch(*Conn) func() { return func() {} }

func endDiscovery() {}
