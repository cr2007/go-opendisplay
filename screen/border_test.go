package screen

import (
	"image"
	"testing"
)

type layer struct {
	ink      byte
	from, to int
}

func TestRuleLevelsMatchFrameworkSpec(t *testing.T) {
	const d, l, n = '#', '.', '_'
	spec := map[int]struct {
		w, stagger int
		layers     []layer
	}{
		2: {12, 3, []layer{{l, 0, 1}, {d, 1, 5}, {n, 5, 6}, {l, 6, 7}, {d, 7, 11}, {n, 11, 12}}},
		3: {8, 3, []layer{{l, 0, 1}, {d, 1, 3}, {n, 3, 4}, {l, 4, 5}, {d, 5, 7}, {n, 7, 8}}},
		4: {2, 1, []layer{{d, 0, 1}, {l, 1, 2}}},
		5: {8, 3, []layer{{d, 0, 1}, {l, 1, 3}, {n, 3, 4}, {d, 4, 5}, {l, 5, 7}, {n, 7, 8}}},
		6: {12, 3, []layer{{d, 0, 1}, {l, 1, 5}, {n, 5, 6}, {d, 6, 7}, {l, 7, 11}, {n, 11, 12}}},
	}
	for level, s := range spec {
		c := NewSize(48, 4, false)
		c.Rule(image.Rect(0, 0, 48, 2), level)
		for row := range 2 {
			for x := range 48 {
				pos, want := (x+s.stagger*row)%s.w, false
				for _, ly := range s.layers {
					if pos >= ly.from && pos < ly.to {
						want = ly.ink == d
					}
				}
				if got := c.ink(x, row); got != want {
					t.Fatalf("level %d row %d x %d: ink %v, want %v", level, row, x, got, want)
				}
			}
		}
	}
}
