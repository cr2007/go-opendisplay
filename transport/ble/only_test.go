package ble

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	opendisplay "github.com/cr2007/go-opendisplay"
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
	c := Found{Name: "OD000000", Address: "AA:BB:CC:DD:EE:00", RSSI: -50}
	_, err := only([]Found{a, b, c})
	se, ok := errors.AsType[*SeveralError](err)
	if !ok {
		t.Fatalf("three displays: %v; want a SeveralError", err)
	}
	var got []string
	for _, f := range se.Found {
		got = append(got, f.Address)
	}
	if want := []string{c.Address, b.Address, a.Address}; !slices.Equal(got, want) {
		t.Fatalf("three displays: %v; want %v, strongest first, then by address", got, want)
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
	for _, name := range []string{"AABBCCDDEE02", "a name of 17 char", "a name with exactly 36 characters ok"} {
		if !(Found{Name: name}).Matches(name) {
			t.Errorf("the name %q did not match", name)
		}
	}
}

type advertAt struct {
	at time.Duration
	f  Found
}

// scanAt gives a scan that reports each advert at its time from the start
// and then waits for the end of ctx, as Scan does.
func scanAt(adverts []advertAt) func(context.Context, func(Found)) error {
	return func(ctx context.Context, fn func(Found)) error {
		start := time.Now()
		for _, a := range adverts {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(a.at - time.Since(start)):
				fn(a.f)
			}
		}
		<-ctx.Done()
		return nil
	}
}

func TestFindOnlyGivesTheScanError(t *testing.T) {
	off := errors.New("the adapter is off")
	_, err := findOnly(t.Context(), func(context.Context, func(Found)) error { return off })
	if !errors.Is(err, off) {
		t.Errorf("error %v, want %v and not a missing display", err, off)
	}
}

func TestFindOnlyWaitsForALateDisplay(t *testing.T) {
	a := Found{Name: "OD111111", Address: "AA:BB:CC:DD:EE:01"}
	b := Found{Name: "OD222222", Address: "AA:BB:CC:DD:EE:02"}
	const s, ns = time.Second, time.Nanosecond
	for _, c := range []struct {
		name    string
		adverts []advertAt
		want    string
		took    time.Duration
	}{
		{"one in 5 s", []advertAt{{2 * s, a}}, a.Address, 5 * s},
		{"one just before 5 s", []advertAt{{5*s - ns, a}}, a.Address, 5 * s},
		{"two in 5 s", []advertAt{{1 * s, a}, {4 * s, b}}, "2 displays", 5 * s},
		{"a second after 5 s", []advertAt{{4 * s, a}, {6 * s, b}}, a.Address, 5 * s},
		{"one just after 5 s", []advertAt{{5*s + ns, a}}, a.Address, 10*s + ns},
		{"one at 7 s", []advertAt{{7 * s, a}}, a.Address, 12 * s},
		{"a second in the window", []advertAt{{7 * s, a}, {12*s - ns, b}}, "2 displays", 12 * s},
		{"a second after the window", []advertAt{{7 * s, a}, {12*s + ns, b}}, a.Address, 12 * s},
		{"one just before 20 s", []advertAt{{20*s - ns, a}}, a.Address, 20 * s},
		{"one after 20 s", []advertAt{{20*s + ns, a}}, "none", 20 * s},
		{"none", nil, "none", 20 * s},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				// Step 1: In fake time, let each display answer at its time.
				start := time.Now()
				f, err := findOnly(t.Context(), scanAt(c.adverts))
				took := time.Since(start)
				// Step 2: Name the result: an address, "none" or a count of displays.
				got := f.Address
				if se, ok := errors.AsType[*SeveralError](err); ok {
					got = fmt.Sprintf("%d displays", len(se.Found))
				} else if errors.Is(err, ErrNotFound) {
					got = "none"
				} else if err != nil {
					got = err.Error()
				}
				if got != c.want || took != c.took {
					t.Errorf("got %q after %v, want %q after %v", got, took, c.want, c.took)
				}
			})
		})
	}
}

func TestFindDefaultStopsAtTheDisplayOfTheOnlyKey(t *testing.T) {
	a := Found{Name: "OD111111", Address: "AA:BB:CC:DD:EE:01"}
	b := Found{Name: "OD222222", Address: "AA:BB:CC:DD:EE:02"}
	const s = time.Second
	both := []advertAt{{1 * s, b}, {2 * s, a}}
	for _, c := range []struct {
		name    string
		keys    []Found
		adverts []advertAt
		want    string
		took    time.Duration
	}{
		{"its display alone", []Found{a}, []advertAt{{1 * s, a}}, a.Address, 1 * s},
		{"another display first", []Found{a}, both, a.Address, 2 * s},
		{"its display after 5 s", []Found{a}, []advertAt{{7 * s, a}}, a.Address, 7 * s},
		{"its display after 5 s, another one first", []Found{a}, []advertAt{{1 * s, b}, {6 * s, a}}, a.Address, 6 * s},
		{"only another display", []Found{a}, []advertAt{{1 * s, b}}, b.Address, 20 * s},
		{"no key", nil, []advertAt{{1 * s, a}}, a.Address, 5 * s},
		{"two keys", []Found{a, b}, both, "several", 5 * s},
		{"two keys, one display", []Found{a, b}, []advertAt{{1 * s, a}}, a.Address, 5 * s},
	} {
		t.Run(c.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			for _, f := range c.keys {
				if err := opendisplay.SaveKey(opendisplay.KeyPath(f.Address), make([]byte, 16)); err != nil {
					t.Fatal(err)
				}
				if err := opendisplay.SaveKey(opendisplay.KeyPath(f.Address)+".old", make([]byte, 16)); err != nil {
					t.Fatal(err)
				}
			}
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				f, err := findDefault(t.Context(), scanAt(c.adverts))
				took, got := time.Since(start), f.Address
				if _, ok := errors.AsType[*SeveralError](err); ok {
					got = "several"
				}
				if got != c.want || took != c.took {
					t.Errorf("got %q (%v) after %v, want %q after %v", got, err, took, c.want, c.took)
				}
			})
		})
	}
}

func TestFindDefaultNeedsAHomeForTheOnlyKey(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	t.Chdir(t.TempDir())
	if err := opendisplay.SaveKey("AABBCCDDEE01.key", make([]byte, 16)); err != nil {
		t.Fatal(err)
	}
	if got := onlyKey(); got != "" {
		t.Errorf("only key %q with no home folder, want none", got)
	}
}
