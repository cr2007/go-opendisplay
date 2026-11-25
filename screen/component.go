package screen

import "image"

// The value sizes (.value--*). Each is a Style; draw a value with Text.
var (
	ValueXXSmall = Style{TRMNL16Bold, 16, 16}
	ValueXSmall  = Style{Inter, 20, 24}
	ValueSmall   = Style{Inter, 26, 29}
	ValueBase    = Style{Inter, 38, 42}
	ValueLarge   = Style{Inter, 58, 70}
	ValueXLarge  = Style{Inter, 74, 86}
	ValueXXLarge = Style{Inter, 96, 108}
	ValueMega    = Style{Inter, 170, 180}
)

// The screen and layout spacing of the og profile (base/_screen.scss).
const (
	Gap       = 10 // screen padding, layout gap, title bar padding
	GapSmall  = 7
	GapMedium = 16
	GapLarge  = 20
)

// FullView paints a full view and returns its layout box. With a title or an
// instance it paints the 40 px title bar at the bottom (y 430 to 470) and
// the layout box ends 10 px above it.
func (c *Canvas) FullView(title, instance string) image.Rectangle {
	content := image.Rect(Gap, Gap, Width-Gap, Height-Gap)
	if title == "" && instance == "" {
		return content
	}
	bar := image.Rect(content.Min.X, content.Max.Y-40, content.Max.X, content.Max.Y)
	c.titleBar(bar, title, instance, bar, 10)
	content.Max.Y = bar.Min.Y - Gap
	return content
}

// Mashup2x2 paints the dotted frames of a 2x2 mashup and returns the four
// cells (385x225 each, gap 10), row by row.
func (c *Canvas) Mashup2x2() [4]image.Rectangle {
	w, h := (Width-3*Gap)/2, (Height-3*Gap)/2
	var cells [4]image.Rectangle
	for i := range cells {
		x, y := Gap+i%2*(w+Gap), Gap+i/2*(h+Gap)
		cells[i] = image.Rect(x, y, x+w, y+h)
		c.DottedFrame(cells[i])
	}
	return cells
}

// Quadrant paints the view of a mashup cell and returns its layout box: the
// cell less 10 px padding, and less the 32 px title bar when a title or an
// instance is set. The cell clips the title bar to its 7 px radius.
func (c *Canvas) Quadrant(cell image.Rectangle, title, instance string) image.Rectangle {
	if title == "" && instance == "" {
		return cell.Inset(Gap)
	}
	bar := image.Rect(cell.Min.X, cell.Max.Y-32, cell.Max.X, cell.Max.Y)
	c.titleBar(bar, title, instance, cell, 7)
	cell.Max.Y = bar.Min.Y
	return cell.Inset(Gap)
}

// titleBar paints a title bar in bar, clipped to clip with radius. The text
// is TRMNL16 Bold with 1 px top padding, centred in the height, with the
// contrast stroke.
func (c *Canvas) titleBar(bar image.Rectangle, title, instance string, clip image.Rectangle, radius int) {
	c.paint(bar, Gray70, bar.Min, clip, radius)
	st := TitleBarText
	top := bar.Min.Y + (bar.Dy()-st.LineHeight)/2 + 1 // (h-17)/2 rounded up, then the padding
	if title != "" {
		c.StrokedText(bar.Min.X+Gap, top, st, title)
	}
	if instance != "" {
		c.StrokedText(bar.Max.X-Gap-st.Width(instance), top, st, instance)
	}
}

// Columns splits r into n columns with gap between them, as the framework
// grid and columns do. Edges snap to the nearest px, like Chromium.
func Columns(r image.Rectangle, n, gap int) []image.Rectangle {
	out := make([]image.Rectangle, n)
	w := r.Dx() + gap
	for i := range out {
		left := (2*i*w + n) / (2 * n)
		right := (2*(i+1)*w - 2*gap*n + n) / (2 * n)
		out[i] = image.Rect(r.Min.X+left, r.Min.Y, r.Min.X+right, r.Max.Y)
	}
	return out
}

// Item paints an item at (x, y): the 10 px meta chip, 7 px margin, 2 px gap,
// then the title (.title--small) and the description. It returns the height.
// emphasis 1 to 3 picks the chip grey: gray-70, gray-40 or gray-20. A
// non-empty index draws in the chip with the contrast stroke.
func (c *Canvas) Item(x, y int, emphasis int, index, title, desc string) int {
	h := TitleSmall.LineHeight
	if desc != "" {
		h += 1 + Description.LineHeight // .description has 1 px top padding in an item
	}
	chip := Gray70
	switch emphasis {
	case 2:
		chip = Gray40
	case 3:
		chip = Gray20
	}
	c.Fill(image.Rect(x, y, x+10, y+h), chip, 3)
	if index != "" {
		st := Style{TRMNL12, 12, 12}
		c.StrokedText(x+(10-st.Width(index))/2, y+(h-st.LineHeight)/2, st, index)
	}
	tx := x + 10 + GapSmall + 2
	// .content hides its overflow: descenders below the last line box clip.
	c.clip = image.Rect(tx, y, Width, y+h)
	defer func() { c.clip = image.Rectangle{} }()
	c.Text(tx, y, TitleSmall, title)
	if desc != "" {
		c.Text(tx, y+TitleSmall.LineHeight+1, Description, desc)
	}
	return h
}

// ProgressBar paints a progress bar of width w at (x, y): the label and the
// value text on one row, 5 px margin, then the 24 px track. The track has a
// 1 px black border, radius 10 and a gray-70 fill; the bar is gray-40,
// gray-20 or gray-10 for emphasis 1, 2 or 3. pct is 0 to 100. It returns the
// height.
func (c *Canvas) ProgressBar(x, y, w int, label, value string, pct, emphasis int) int {
	c.Text(x, y, LabelBase, label)
	if value != "" {
		c.Text(x+w-LabelBase.Width(value), y, LabelBase, value)
	}
	track := image.Rect(x, y+LabelBase.LineHeight+5, x+w, y+LabelBase.LineHeight+5+24)
	inner := track.Inset(1)
	// The background paints under the border; its tile starts at the
	// padding box.
	c.paint(track, Gray70, inner.Min, track, 10)
	bar := Gray40
	switch emphasis {
	case 2:
		bar = Gray20
	case 3:
		bar = Gray10
	}
	fill := inner
	fill.Max.X = inner.Min.X + (max(0, min(pct, 100))*inner.Dx()+50)/100 // a px with half coverage or more paints
	c.paint(fill, bar, fill.Min, inner, 9)
	c.StrokeRounded(track, 10)
	return track.Max.Y - y
}
