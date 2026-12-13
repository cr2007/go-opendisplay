// Package fwsim holds firmware rules that the fake displays share. The rules
// come from firmware 2.27.1 (src/display_service.cpp, src/communication.cpp).
package fwsim

import (
	"encoding/binary"

	"github.com/cr2007/go-opendisplay/protocol"
)

// PipeStartACK gives the 0x80 START reply: the limits of the display and the
// flags, bit 0 for selective repeat and bit 1 for an accepted partial START.
func PipeStartACK(maxW, maxN byte, maxFrame uint16, selective, partial bool) []byte {
	var flags byte
	if selective {
		flags |= 0x01
	}
	if partial {
		flags |= protocol.PipeFlagPartial
	}
	return append(binary.LittleEndian.AppendUint16([]byte{0x00, 0x80, protocol.PipeVersion, maxW, maxN}, maxFrame), flags)
}
