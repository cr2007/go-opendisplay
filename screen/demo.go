package screen

import "image"

// Demo renders a status board: the framework's own 1-bit dashboard
// composition (app/views/framework_tests/visual/_dashboard.html.erb) without
// its progress dots. The layout box positions come from the framework
// baseline screenshot; the parts inside each box come from the components.
func Demo(dark bool) *Canvas {
	c := New(dark)
	demo(c)
	return c
}

func demo(c *Canvas) {
	lay := c.FullView("Framework readiness", "Local verification")

	// Row 1: three stat cards, grid of 3 with a 16 px gap, padding 12.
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
		// .label--small: 1 px padding, plus 2 px top padding in an item.
		c.Text(r.Min.X+12, r.Max.Y-12-1-LabelSmall.LineHeight, LabelSmall, s.label)
	}

	c.Divider(lay.Min.X, 214, lay.Dx())

	// Row 2: two columns, 20 px gap.
	cols := Columns(image.Rect(lay.Min.X, 263, lay.Max.X, lay.Max.Y), 2, GapLarge)
	y := cols[0].Min.Y
	y += c.Item(cols[0].Min.X, y, 1, "", "Runtime suite", "Behavioral coverage in Chromium") + GapMedium
	c.Item(cols[0].Min.X, y, 1, "", "Visual suite", "Paint and component baselines")

	x, w := cols[1].Min.X, cols[1].Dx()
	y = cols[1].Min.Y
	y += c.ProgressBar(x, y, w, "Launch checklist", "75%", 75, 2) + GapLarge
	c.Text(x, y, LabelBase, "Release stages")
}
