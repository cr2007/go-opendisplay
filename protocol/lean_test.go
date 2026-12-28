package protocol

import (
	"cmp"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"testing"
)

// leanRows gives the n rows of a table that a Lean program in spec/lean wrote.
func leanRows(t *testing.T, name string, n int) []string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != n {
		t.Fatalf("%s: %d rows, want %d", name, len(lines), n)
	}
	return lines
}

func TestAckedIndexesMatchesLean(t *testing.T) {
	for _, line := range leanRows(t, "testdata/lean_acked.txt", 400) {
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
}

func TestConfigReaderMatchesLean(t *testing.T) {
	for _, line := range leanRows(t, "testdata/lean_config.txt", 448) {
		want, frames, _ := strings.Cut(line, " : ")
		var r ConfigReader
		adds, end := 0, "more"
		for _, f := range strings.Fields(frames) {
			raw, err := hex.DecodeString(strings.Trim(f, "-"))
			if err != nil {
				t.Fatalf("%q: %v", line, err)
			}
			done, err := r.Add(raw)
			adds++
			if err != nil {
				end = "fail"
				break
			}
			if done {
				end = cmp.Or(hex.EncodeToString(r.Bytes()), "-")
				break
			}
		}
		if got := fmt.Sprintf("%d %d %s", adds, r.Total, end); got != want {
			t.Fatalf("frames %s:\n got %s\nwant %s", frames, got, want)
		}
	}
}
