package ble

import (
	"errors"
	"strings"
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

func TestAddressTargetIgnoresNames(t *testing.T) {
	const mac, id = "AA:BB:CC:DD:EE:02", "01234567-89ab-cdef-0123-456789abcdef"
	for _, target := range []string{mac, id} {
		f := Found{Address: "AA:BB:CC:DD:EE:01", Name: target}
		if f.Matches(target) {
			t.Errorf("the name %q matched an address target", target)
		}
		if !(Found{Address: target}).Matches(strings.ToLower(target)) {
			t.Errorf("the address %q did not match", target)
		}
	}
	for _, name := range []string{"AABBCCDDEE02", "a name of 17 char"} {
		if !(Found{Name: name}).Matches(name) {
			t.Errorf("the name %q did not match", name)
		}
	}
}
