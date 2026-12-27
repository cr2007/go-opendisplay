package opendisplay

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/cr2007/go-opendisplay/protocol"
)

func TestRenewAfterAForgedVersionAnswer(t *testing.T) {
	for name, forged := range map[string]map[uint16][][]byte{
		"no attack":   {},
		"v2 required": {protocol.CmdAuthenticate: {{0x00, 0x50, protocol.AuthV2Required}}},
		"not configured": {
			protocol.CmdAuthenticate:    {{0x00, 0x50, protocol.AuthNotConfig}},
			protocol.CmdFirmwareVersion: {{0x00, 0x43, 3, 4, 0}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r, d := openRelay(t)
				attack := true
				r.answer = func(op uint16) [][]byte {
					if op == cmdSecStatus {
						return [][]byte{}
					}
					if attack {
						return forged[op]
					}
					return nil
				}
				d.lost = true
				_, _ = d.ReadMSD()
				attack = false
				if _, err := d.ReadMSD(); err != nil {
					t.Errorf("the first command after the attack: %v", err)
				}
			})
		})
	}
}

func TestLateReplyDoesNotEndTheWaitForARenew(t *testing.T) {
	r, d := openRelay(t)
	d.lost = true
	r.reply([]byte{0x00, 0x42, 0, 0})
	if _, err := d.read(time.Second); err != nil {
		t.Fatal(err)
	}
	if !d.lost {
		t.Error("a sealed reply of the old session cancelled the renew")
	}
}
