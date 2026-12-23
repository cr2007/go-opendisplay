package screen

import "image"

// Demo renders a status board: the framework's own 1-bit dashboard
// composition (app/views/framework_tests/visual/_dashboard.html.erb). The
// layout box positions come from the framework
// baseline screenshot; the parts inside each box come from the components.
func Demo(dark bool) *Canvas {
	c := New(dark)
	demo(c)
	return c
}

func demo(c *Canvas) {
	lay := c.FullView("Framework readiness", "Local verification")

	cards := Columns(image.Rect(lay.Min.X, 58, lay.Max.X, 167), 3, GapMedium)
	stats := []struct {
		bg           Gray
		value, label string
	}{{Gray70, "42", "Open PRs"}, {Gray55, "98%", "Checks passing"}, {White, "3.2", "Framework"}}
	for i, s := range stats {
		r := cards[i]
		if s.bg == White {
			c.DottedFrame(r)
		} else {
			c.Fill(r, s.bg, 10)
		}
		c.Text(r.Min.X+12, r.Min.Y+12, ValueLarge, s.value)
		c.Text(r.Min.X+12, r.Max.Y-12-LabelSmall.LineHeight, LabelSmall, s.label)
	}

	c.Divider(lay.Min.X, 214, lay.Dx())

	cols := Columns(image.Rect(lay.Min.X, 263, lay.Max.X, lay.Max.Y), 2, GapLarge)
	y := cols[0].Min.Y
	y += c.Item(cols[0].Min.X, y, 1, "", "Runtime suite", "Behavioral coverage in Chromium") + GapMedium
	c.Item(cols[0].Min.X, y, 1, "", "Visual suite", "Paint and component baselines")

	x, w := cols[1].Min.X, cols[1].Dx()
	y = cols[1].Min.Y
	y += c.ProgressBar(x, y, w, "Launch checklist", "75%", 75, 2) + GapLarge
	c.Text(x, y, LabelBase, "Release stages")
	c.progressDots(x, y+LabelBase.LineHeight+5)
}

// progressDots paints the four 16x16 dots of the framework demo at (x, y):
// two filled, the current one and one empty, 7 px apart.
func (c *Canvas) progressDots(x, y int) {
	for i, art := range []*[16]string{&dotFilled, &dotFilled, &dotCurrent, &dotEmpty} {
		for v, row := range art {
			for u := range len(row) {
				if row[u] == '#' {
					c.set(x+i*23+u, y+v, true)
				}
			}
		}
	}
}

var (
	dotFilled = [16]string{
		".....######.....",
		"....########....",
		"...##########...",
		"..############..",
		".##############.",
		"################",
		"################",
		"################",
		"################",
		"################",
		"################",
		".##############.",
		"..############..",
		"...##########...",
		"....########....",
		".....######.....",
	}
	dotCurrent = [16]string{
		".....######.....",
		"....##.#.#.#....",
		"...##.#.#.#.#...",
		"..##.#.#.#.#.#..",
		".##.###.###.###.",
		"##.#.#.#.#.#.#..",
		"#.#.#.#.#.#.#.##",
		"##.#.#.#.#.#.#.#",
		"###.###.###.####",
		"##.#.#.#.#.#.#.#",
		"#.#.#.#.#.#.#.#.",
		".#.#.#.#.#.#.##.",
		"..#.###.###.##..",
		"...#.#.#.#.##...",
		"....#.#.#.##....",
		"......####......",
	}
	dotEmpty = [16]string{
		".....######.....",
		"....#.#.#.##....",
		"...#........#...",
		"..#.#.#.#.#.##..",
		".#............#.",
		"#.#.#.#.#.#.#.#.",
		"#..............#",
		"#.#.#.#.#.#.#.##",
		"#..............#",
		"#.#.#.#.#.#.#.##",
		"#...............",
		".##.#.#.#.#.#.#.",
		"..#..........#..",
		"...##.#.#.#.#...",
		"....#......#....",
		"......####......",
	}
)
