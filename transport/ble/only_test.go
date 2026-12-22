package ble

import (
	"errors"
	"testing"
)

func TestOnly(t *testing.T) {
	a := Found{Name: "OD111111", Address: "AA:BB:CC:DD:EE:01", RSSI: -80}
	b := Found{Name: "OD222222", Address: "AA:BB:CC:DD:EE:02", RSSI: -50}
	if _, err := only(nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no display: %v", err)
	}
	if f, err := only([]Found{a}); err != nil || f.Address != a.Address {
		t.Fatalf("one display: %v, %v", f, err)
	}
	_, err := only([]Found{a, b})
	se, ok := errors.AsType[*SeveralError](err)
	notBothStrongestFirst := !ok || len(se.Found) != 2 || se.Found[0].Address != b.Address
	if notBothStrongestFirst {
		t.Fatalf("two displays: %v; want both, strongest first", err)
	}
}
