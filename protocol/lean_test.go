package protocol

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestAckedIndexesMatchesLean(t *testing.T) {
	b, err := os.ReadFile("testdata/lean_acked.txt")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	for _, line := range lines {
		in, want, _ := strings.Cut(line, ":")
		var highest byte
		var mask uint32
		var base int
		if _, err := fmt.Sscan(in, &highest, &mask, &base); err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		var got []string
		AckedIndexes(highest, mask, base, func(i int) { got = append(got, fmt.Sprint(i)) })
		if g := strings.Join(got, " "); g != strings.TrimSpace(want) {
			t.Fatalf("number %d, mask %08x, base %d:\n got %s\nwant %s", highest, mask, base, g, want)
		}
	}
	if len(lines) != 400 {
		t.Fatalf("%d rows, want 400", len(lines))
	}
}
