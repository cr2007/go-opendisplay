package payload

import (
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
)

func TestHzToIndexMatchesLean(t *testing.T) {
	b, err := os.ReadFile("testdata/lean_pitch.txt")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	for _, line := range lines {
		var k, hz int
		if _, err := fmt.Sscan(line, &k, &hz); err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		if got := HzToIndex(hz); got < k {
			t.Errorf("HzToIndex(%d) = %d, want at least %d", hz, got, k)
		}
		if got := HzToIndex(hz - 1); hz > 1 && got >= k {
			t.Errorf("HzToIndex(%d) = %d, want below %d", hz-1, got, k)
		}
	}
	if len(lines) != 255 {
		t.Fatalf("%d rows, want 255", len(lines))
	}
	for hz := 2; hz <= 1<<20; hz++ {
		if HzToIndex(hz) < HzToIndex(hz-1) {
			t.Fatalf("HzToIndex(%d) < HzToIndex(%d)", hz, hz-1)
		}
	}
	for _, hz := range []int{1 << 20, math.MaxInt32, math.MaxInt} {
		if got := HzToIndex(hz); got != 255 {
			t.Errorf("HzToIndex(%d) = %d, want 255", hz, got)
		}
	}
}

func TestNoteLengthWithinHalfUnit(t *testing.T) {
	for tempo := 1; tempo <= 20000; tempo++ {
		o := MelodyOptions{Tempo: tempo, Repeats: 1}
		for frac := range validFracs {
			for _, mod := range []string{"", ".", "t"} {
				marker := fmt.Sprintf("/%d%s", frac, mod)
				ms, err := durationMS(marker, o)
				if err != nil {
					continue
				}
				s, err := parseToken("R"+marker, o)
				if err != nil {
					t.Fatal(err)
				}
				if got := float64(s.DurationUnits) * durationUnitMS; ms >= 2.5 && math.Abs(got-ms) > 2.5+1e-9 {
					t.Fatalf("tempo %d %s: %.4f ms plays as %.0f ms", tempo, marker, ms, got)
				}
			}
		}
	}
}
