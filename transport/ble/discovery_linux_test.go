package ble

import (
	"testing"
	"time"
)

func TestAwaitStoppedReturnsOnceIdle(t *testing.T) {
	stops, polls := 0, 0
	start := time.Now()
	awaitStopped(func() { stops++ }, func() bool { polls++; return polls < 3 }, time.Second)
	if stops != 3 || time.Since(start) > 500*time.Millisecond {
		t.Fatalf("%d stops in %v; want 3 stops and no long wait", stops, time.Since(start))
	}
}

func TestAwaitStoppedGivesUp(t *testing.T) {
	start := time.Now()
	awaitStopped(func() {}, func() bool { return true }, 200*time.Millisecond)
	if d := time.Since(start); d < 200*time.Millisecond || d > 500*time.Millisecond {
		t.Fatalf("waited %v; want about 200ms", d)
	}
}
