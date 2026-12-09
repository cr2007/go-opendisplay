package screen

import (
	"bufio"
	"bytes"
	"image"
	"os"
	"strconv"
	"strings"
	"testing"
	"unicode"

	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

var withInter = Style{Font: TRMNL12, Size: 12, LineHeight: 12, Fallback: []Style{{Font: Inter, Size: 12}}}

var fixtureA = []string{"..#..", "#####", "#.#.#", "#####", "..#..", "..#..", "..#.."}

func loadFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/fonts/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// glyphRows gives the ink of "中" in lead+"中" drawn with st, as rows from its
// top, and the row of its last ink below the line box top.
func glyphRows(st Style, lead string) ([]string, int) {
	both, _ := st.mask(0, 0, lead+"中")
	x, _ := st.mask(0, 0, lead)
	ink := image.Rectangle{}
	on := func(p image.Point) bool {
		return p.In(both.Rect) && both.AlphaAt(p.X, p.Y).A != 0 && !(p.In(x.Rect) && x.AlphaAt(p.X, p.Y).A != 0)
	}
	for y := both.Rect.Min.Y; y < both.Rect.Max.Y; y++ {
		for px := both.Rect.Min.X; px < both.Rect.Max.X; px++ {
			if on(image.Pt(px, y)) {
				ink = ink.Union(image.Rect(px, y, px+1, y+1))
			}
		}
	}
	var rows []string
	for y := ink.Min.Y; y < ink.Max.Y; y++ {
		var b strings.Builder
		for px := ink.Min.X; px < ink.Max.X; px++ {
			b.WriteByte(".#"[btoi(on(image.Pt(px, y)))])
		}
		rows = append(rows, b.String())
	}
	return rows, ink.Max.Y - 1
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// scaled gives rows with each pixel as a k x k block.
func scaled(rows []string, k int) []string {
	var out []string
	for _, r := range rows {
		var b strings.Builder
		for _, c := range r {
			b.WriteString(strings.Repeat(string(c), k))
		}
		for range k {
			out = append(out, b.String())
		}
	}
	return out
}

// TestPixelFallbackIsExact draws the fixture glyph after a lead that puts the
// pen on a fraction of a px (Inter 11 px "h" ends at x.5, "t" at x.59).
func TestPixelFallbackIsExact(t *testing.T) {
	type tc struct {
		file string
		k    int
		main Style
		lead string
	}
	var cases []tc
	for _, file := range []string{"fixture.ttf", "fixture.otf"} {
		for _, k := range []int{1, 2} {
			for _, lead := range []string{"x", "h", "t"} {
				cases = append(cases, tc{file, k, Style{Font: Inter, Size: 11, LineHeight: 14}, lead},
					tc{file, k, Style{Font: Inter, Size: 20, LineHeight: 24}, lead},
					tc{file, k, Style{Font: TRMNL16, Size: 16, LineHeight: 20}, lead})
			}
		}
	}
	for _, c := range cases {
		f, err := NewFont(loadFixture(t, c.file))
		if err != nil {
			t.Fatal(c.file, err)
		}
		st := c.main
		st.Fallback = []Style{{Font: f, Size: 10 * c.k}}
		rows, bottom := glyphRows(st, c.lead)
		if want := scaled(fixtureA, c.k); strings.Join(rows, "\n") != strings.Join(want, "\n") {
			t.Fatalf("%+v: got\n%s\nwant\n%s", c, strings.Join(rows, "\n"), strings.Join(want, "\n"))
		}
		if bottom != st.Baseline()-1 {
			t.Fatalf("%+v: last row %d, baseline %d", c, bottom, st.Baseline())
		}
	}
}

func TestNoKernAcrossFonts(t *testing.T) {
	inter := Style{Font: Inter, Size: 12}
	for _, s := range []string{"ЀA", "ЀT", "Ѐ/"} {
		var want fixed.Int26_6
		for _, r := range s {
			st := Description
			if !st.Has(r) {
				st = inter
			}
			p, _ := st.layout(string(r))
			want += p[1]
		}
		if p, _ := withInter.layout(s); p[2] != want {
			t.Fatalf("%q: advance %v, want the sum of its runs %v", s, p[2], want)
		}
	}
}

func TestNewFonts(t *testing.T) {
	fs, err := NewFonts(loadFixture(t, "fixture.ttc"))
	if err != nil || len(fs) != 2 {
		t.Fatalf("%d fonts, %v", len(fs), err)
	}
	b := []string{"#####", "#...#", "#.#.#", "#...#", "#####", "..#..", "..#.."}
	for i, want := range [][]string{fixtureA, b} {
		rows, _ := glyphRows(Style{Font: Inter, Size: 20, LineHeight: 24, Fallback: []Style{{Font: fs[i], Size: 10}}}, "x")
		if strings.Join(rows, "\n") != strings.Join(want, "\n") {
			t.Fatalf("font %d draws\n%s", i, strings.Join(rows, "\n"))
		}
	}
	for _, c := range []struct {
		data []byte
		want string
	}{
		{loadFixture(t, "fixture.ttc"), "use NewFonts"},
		{loadFixture(t, "blank.ttf"), "no glyph outlines"},
		{[]byte("wOF2\x00\x01\x00\x00"), "WOFF"},
		{[]byte("not a font"), "screen: sfnt"},
	} {
		if _, err := NewFont(c.data); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%q: error %v, want %q", c.data[:4], err, c.want)
		}
	}
}

func TestHas(t *testing.T) {
	if Description.Has('ặ') || !Description.Has('é') {
		t.Fatal("TRMNL12 coverage")
	}
	if !withInter.Has('ặ') || withInter.Has('中') {
		t.Fatal("fallback coverage")
	}
	for _, r := range "\u200d\u200b\u200e\ufe0f\u00ad\u2060" {
		if !Description.Has(r) {
			t.Fatalf("%U: an ignorable rune draws as nothing, so Has is true", r)
		}
	}
}

func TestIgnorableRunesHaveNoWidthAndNoInk(t *testing.T) {
	for _, st := range []Style{Description, ValueSmall, withInter} {
		want := New(false)
		w := want.Text(5, 5, st, "ab")
		for _, r := range "\u200d\u200b\u200e\u200f\ufe0f\u00ad\uFEFF\u2060\u034f" {
			s := "a" + string(r) + "b"
			got := New(false)
			if g := got.Text(5, 5, st, s); g != w || st.Width(s) != w || !bytes.Equal(got.Pix, want.Pix) {
				t.Fatalf("%d px %q: advance %d, want %d, or other pixels", st.Size, s, g, w)
			}
		}
	}
}

func TestMarkStaysWithItsBase(t *testing.T) {
	var buf sfnt.Buffer
	for s, want := range map[string]*Font{"Ж\u0301": Inter, "e\u0301": TRMNL12, "\u0301": TRMNL12} {
		for i, k := range withInter.glyphStyles(&buf, []rune(s)) {
			if withInter.pick(k).Font != want {
				t.Fatalf("%q rune %d: wrong font", s, i)
			}
		}
	}
}

func TestFallbackWidthIsTextAdvance(t *testing.T) {
	fx, err := NewFont(loadFixture(t, "fixture.ttf"))
	if err != nil {
		t.Fatal(err)
	}
	st := Style{Font: Inter, Size: 26, LineHeight: 29, Fallback: []Style{{Font: TRMNL12, Size: 12}, {Font: fx, Size: 20}}}
	for _, s := range []string{"aặb", "ặ", "Жé x ặ", "a中b", "中\u200d中", "Đặng Thị Ngọc Hân 中"} {
		for _, style := range []Style{withInter, st} {
			if w, c := style.Width(s), New(false); w != c.Text(0, 0, style, s) {
				t.Fatalf("%q: Width %d is not the Text advance", s, w)
			}
		}
	}
}

func TestFallbackKeepsCoveredText(t *testing.T) {
	a, b := New(false), New(false)
	wa := a.StrokedText(10, 10, Description, sample)
	wb := b.StrokedText(10, 10, withInter, sample)
	if wa != wb || !bytes.Equal(a.Pix, b.Pix) {
		t.Fatal("a fully covered string drew differently")
	}
}

// TestIgnorableMatchesUCD compares ignorable with Default_Ignorable_Code_Point
// in the Unicode data file of the Unicode version of package unicode.
func TestIgnorableMatchesUCD(t *testing.T) {
	file := "testdata/default-ignorable-" + unicode.Version + ".txt"
	f, err := os.Open(file)
	if err != nil {
		t.Skipf("no %s for this Go version: %v", file, err)
	}
	defer f.Close()
	want := map[rune]bool{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		field, _, ok := strings.Cut(sc.Text(), ";")
		if !ok || strings.HasPrefix(field, "#") {
			continue
		}
		lo, hi, _ := strings.Cut(strings.TrimSpace(field), "..")
		a, _ := strconv.ParseUint(lo, 16, 32)
		b := a
		if hi != "" {
			b, _ = strconv.ParseUint(hi, 16, 32)
		}
		for r := a; r <= b; r++ {
			want[rune(r)] = true
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if len(want) < 4000 {
		t.Fatalf("read %d code points from %s", len(want), file)
	}
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if ignorable(r) != want[r] {
			t.Fatalf("%U: ignorable %v, Unicode %v", r, ignorable(r), want[r])
		}
	}
}

func TestNewFontKeepsWidths(t *testing.T) {
	ttf, err := fontFiles.ReadFile("fonts/TRMNL12-Regular.ttf")
	if err != nil {
		t.Fatal(err)
	}
	f, err := NewFont(ttf)
	if err != nil {
		t.Fatal(err)
	}
	if w := (Style{Font: f, Size: 12, LineHeight: 12}).Width("Pa"); w != 13 {
		t.Fatalf("width %d", w)
	}
}

// TestWidthMatchesHarfBuzz checks Width against HarfBuzz 11 (uharfbuzz): each
// font run shaped alone with kern only, runs picked from the fontTools cmaps.
func TestWidthMatchesHarfBuzz(t *testing.T) {
	fx, err := NewFont(loadFixture(t, "fixture.ttf"))
	if err != nil {
		t.Fatal(err)
	}
	three := Style{Font: Inter, Size: 26, LineHeight: 29, Fallback: []Style{{Font: TRMNL12, Size: 12}, {Font: fx, Size: 20}}}
	for _, c := range []struct {
		st   Style
		s    string
		want int
	}{
		{withInter, "Đặng Thị Ngọc Hân", 109},
		{withInter, "ЀA Ж\u0301 ЀT Ѐ/", 68},
		{withInter, "Pa\u200d ặ\ufe0f x", 35},
		{three, "a中b 中 Ӂ", 94},
	} {
		if w := c.st.Width(c.s); w != c.want {
			t.Errorf("%q: Width %d, HarfBuzz %d", c.s, w, c.want)
		}
	}
}

func TestFakeBold(t *testing.T) {
	f, err := NewFont(loadFixture(t, "fixture.ttf"))
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, r := range fixtureA {
		b := []byte(r + ".")
		for i := len(r); i > 0; i-- {
			if r[i-1] == '#' {
				b[i] = '#'
			}
		}
		want = append(want, string(b))
	}
	plain := Style{Font: Inter, Size: 11, LineHeight: 14, Fallback: []Style{{Font: f, Size: 10}}}
	bold := plain
	bold.Fallback = []Style{{Font: f, Size: 10, FakeBold: true}}
	if rows, _ := glyphRows(bold, "h"); strings.Join(rows, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(rows, "\n"), strings.Join(want, "\n"))
	}
	if bold.Width("h中x") != plain.Width("h中x") {
		t.Fatal("FakeBold changed the advance")
	}
}
