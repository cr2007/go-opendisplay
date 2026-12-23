package screen_test

import (
	"image"

	"github.com/cr2007/go-opendisplay/screen"
)

// smallStatus draws a 296x128 board: small styles and no title bar.
func smallStatus() *screen.Canvas {
	c := screen.NewSize(296, 128, false)
	lay := c.FullView("", "")
	cards := screen.Columns(image.Rect(lay.Min.X, lay.Min.Y, lay.Max.X, lay.Min.Y+52), 3, screen.GapSmall)
	for i, s := range [][2]string{{"42", "Open PRs"}, {"98%", "Checks"}, {"3.2", "Release"}} {
		r := cards[i]
		c.DottedFrame(r)
		c.Text(r.Min.X+8, r.Min.Y+4, screen.ValueSmall, s[0])
		c.Text(r.Min.X+8, r.Max.Y-4-screen.LabelSmall.LineHeight, screen.LabelSmall, s[1])
	}
	c.ProgressBar(lay.Min.X, cards[0].Max.Y+screen.GapSmall, lay.Dx(), "Launch checklist", "75%", 75, 2)
	return c
}

func ExampleNewSize() {
	_ = smallStatus()
}
