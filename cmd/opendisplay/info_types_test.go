package main

import "testing"

func TestInputTypeNames(t *testing.T) {
	for v, want := range map[int]string{1: "button", 2: "switch", 3: "ADC ladder", 9: "type 9"} {
		if got := typeName(inputTypes, v); got != want {
			t.Errorf("input type %d: got %q, want %q", v, got, want)
		}
	}
}
