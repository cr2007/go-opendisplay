package screen

import "testing"

func BenchmarkWidth(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		Description.Width(sample)
	}
}

func BenchmarkDemo(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		Demo(false)
	}
}

func BenchmarkText(b *testing.B) {
	c := New(false)
	b.ReportAllocs()
	for b.Loop() {
		c.Text(10, 10, Description, sample)
	}
}
