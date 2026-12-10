//go:build !unix

package main

import "net"

func listenPrivate(path string) (net.Listener, error) { return net.Listen("unix", path) }

// ownSocket reports true: the temp folder of this system belongs to the user.
func ownSocket(string) bool { return true }

// privateDir reports nil: the temp folder of this system belongs to the user.
func privateDir(string) error { return nil }
