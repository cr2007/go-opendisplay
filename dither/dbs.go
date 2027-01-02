package dither

import (
	"math"
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/cr2007/go-opendisplay/internal/par"
)

const (
	dbsAlphaLum    = 0.193
	dbsAlphaChroma = 0.419
	dbsTruncation  = 2.5
	dbsMinTile     = 64
	dbsMaxRadius   = 64
	dbsEps         = 1e-9
	radToDeg       = 57.2957795130823208767981548141051703
)

type kernel2D struct {
	radius, size int
	data         []float64
}

func (k *kernel2D) at(dx, dy int) float64 { return k.data[(dy+k.radius)*k.size+dx+k.radius] }

func srgbToYyCxCz(c [3]uint8) [3]float64 {
	xyz := srgbToXYZ.mul(linearRGB(c))
	x, y, z := xyz[0]/d65[0], xyz[1]/d65[1], xyz[2]/d65[2]
	return [3]float64{116.0 * xyz[1] / d65[1], 500.0 * (x - y), 200.0 * (y - z)}
}

func gaussianBlur(sigma float64) kernel2D {
	r := int(math.Max(math.Ceil(dbsTruncation*sigma), 1))
	size := 2*r + 1
	g := make([]float64, size)
	sum := 0.0
	for i := range g {
		d := float64(i) - float64(r)
		g[i] = libmExp(-float64(d*d) / float64(float64(2.0*sigma)*sigma))
		sum += g[i]
	}
	data := make([]float64, size*size)
	for i := range data {
		data[i] = float64(g[i/size]*g[i%size]) / float64(sum*sum)
	}
	return kernel2D{r, size, data}
}

func autocorrelate(p *kernel2D) kernel2D {
	pr := p.radius
	radius := 2 * pr
	size := 2*radius + 1
	data := make([]float64, size*size)
	for dy := -radius; dy <= radius; dy++ {
		for dx := -radius; dx <= radius; dx++ {
			s := 0.0
			for uy := max(-pr, -pr-dy); uy <= min(pr, pr-dy); uy++ {
				for ux := max(-pr, -pr-dx); ux <= min(pr, pr-dx); ux++ {
					s += float64(p.at(ux, uy) * p.at(ux+dx, uy+dy))
				}
			}
			data[(dy+radius)*size+dx+radius] = s
		}
	}
	return kernel2D{radius, size, data}
}

func eyeSigmaPx(alpha float64, d DBSParams) float64 {
	pixelDeg := float64(2.54/d.PPI/d.ViewingDistanceCM) * radToDeg
	return alpha / float64(2.0*math.Pi) / pixelDeg
}

func correlate(e []float64, w, h int, c *kernel2D) []float64 {
	r := c.radius
	out := make([]float64, len(e))
	par.For(h, runtime.GOMAXPROCS(0), func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			for x := range w {
				s := 0.0
				dx0, dx1 := max(-r, -x), min(r, w-1-x)
				for dy := max(-r, -y); dy <= min(r, h-1-y); dy++ {
					base := (y+dy)*w + x
					krow := c.data[(dy+r)*c.size+r+dx0 : (dy+r)*c.size+r+dx1+1]
					erow := e[base+dx0:][:len(krow)]
					for i, kv := range krow {
						s += float64(kv * erow[i])
					}
				}
				out[y*w+x] = s
			}
		}
	})
	return out
}

type dbsState struct {
	w, h              int
	inks              [][3]float64
	idx               []uint8
	snap              []uint16
	cpe               [][3]float64
	cppLum, cppChroma *kernel2D
}

func (s *dbsState) pinned(i int) bool { return s.snap != nil && s.snap[i] != 0 }

func (s *dbsState) addKernels(mx, my int, a [3]float64) {
	w, h := s.w, s.h
	k := s.cppLum
	r := k.radius
	x0, x1 := max(0, mx-r), min(w-1, mx+r)
	for y := max(0, my-r); y <= min(h-1, my+r); y++ {
		krow := k.data[(y-my+r)*k.size+x0-mx+r:][:x1-x0+1]
		row := s.cpe[y*w+x0:][:len(krow)]
		for i, kv := range krow {
			row[i][0] += float64(a[0] * kv)
		}
	}
	k = s.cppChroma
	r = k.radius
	x0, x1 = max(0, mx-r), min(w-1, mx+r)
	for y := max(0, my-r); y <= min(h-1, my+r); y++ {
		krow := k.data[(y-my+r)*k.size+x0-mx+r:][:x1-x0+1]
		row := s.cpe[y*w+x0:][:len(krow)]
		for i, kv := range krow {
			c := &row[i]
			c[1] += float64(a[1] * kv)
			c[2] += float64(a[2] * kv)
		}
	}
}

var dbsNeighbours = [8][2]int{{-1, -1}, {0, -1}, {1, -1}, {-1, 0}, {1, 0}, {-1, 1}, {0, 1}, {1, 1}}

type dbsCosts struct {
	cpp0 [3]float64
	cppN [8][3]float64
}

func (s *dbsState) costs() *dbsCosts {
	cpp := [3]*kernel2D{s.cppLum, s.cppChroma, s.cppChroma}
	c := &dbsCosts{cpp0: [3]float64{s.cppLum.at(0, 0), s.cppChroma.at(0, 0), s.cppChroma.at(0, 0)}}
	for ni, nb := range dbsNeighbours {
		for ch := range 3 {
			c.cppN[ni][ch] = c.cpp0[ch] - cpp[ch].at(nb[0], nb[1])
		}
	}
	return c
}

func (s *dbsState) refineTile(x0, y0, x1, y1 int) int {
	c := s.costs()
	accepted := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if !s.pinned(y*s.w+x) && s.refinePixel(x, y, c) {
				accepted++
			}
		}
	}
	return accepted
}

func (s *dbsState) refinePixel(x, y int, c *dbsCosts) bool {
	m := y*s.w + x
	ik := s.inks[s.idx[m]]
	de, toggle := s.bestToggle(m, c)
	if ni := s.bestSwap(x, y, c, de); ni >= 0 {
		nx, ny := x+dbsNeighbours[ni][0], y+dbsNeighbours[ni][1]
		nm := ny*s.w + nx
		kn := s.idx[nm]
		var a, na [3]float64
		for ch := range 3 {
			a[ch] = s.inks[kn][ch] - ik[ch]
			na[ch] = -a[ch]
		}
		s.addKernels(x, y, a)
		s.addKernels(nx, ny, na)
		s.idx[m], s.idx[nm] = kn, s.idx[m]
		return true
	}
	if toggle < 0 {
		return false
	}
	var a [3]float64
	for ch := range 3 {
		a[ch] = s.inks[toggle][ch] - ik[ch]
	}
	s.addKernels(x, y, a)
	s.idx[m] = uint8(toggle)
	return true
}

func (s *dbsState) bestToggle(m int, c *dbsCosts) (bestDE float64, toggle int) {
	k := int(s.idx[m])
	ik, e := s.inks[k], s.cpe[m]
	bestDE, toggle = -dbsEps, -1
	for j, ij := range s.inks {
		if j == k {
			continue
		}
		de := 0.0
		for ch := range 3 {
			a := ij[ch] - ik[ch]
			de += float64(float64(c.cpp0[ch]*a)*a) + float64(float64(2.0*a)*e[ch])
		}
		if de < bestDE {
			bestDE, toggle = de, j
		}
	}
	return bestDE, toggle
}

func (s *dbsState) bestSwap(x, y int, c *dbsCosts, bestDE float64) int {
	m := y*s.w + x
	k := s.idx[m]
	ik, e := s.inks[k], s.cpe[m]
	swap := -1
	for ni, nb := range dbsNeighbours {
		nx, ny := x+nb[0], y+nb[1]
		if nx < 0 || nx >= s.w || ny < 0 || ny >= s.h {
			continue
		}
		nm := ny*s.w + nx
		kn := s.idx[nm]
		if kn == k || s.pinned(nm) {
			continue
		}
		ikn, en := s.inks[kn], s.cpe[nm]
		de := 0.0
		for ch := range 3 {
			a := ikn[ch] - ik[ch]
			de += float64(float64(float64(2.0*a)*a)*c.cppN[ni][ch]) +
				float64(float64(2.0*a)*(e[ch]-en[ch]))
		}
		if de < bestDE {
			bestDE, swap = de, ni
		}
	}
	return swap
}

func dbsRefine(pix []byte, w, h int, pal [][3]uint8, idx []uint8, snap []uint16, d DBSParams) {
	pinned := func(i int) bool { return snap != nil && snap[i] != 0 }
	inks := make([][3]float64, len(pal))
	for i, c := range pal {
		inks[i] = srgbToYyCxCz(c)
	}
	n := w * h
	target := make([][3]float64, n)
	for i := range target {
		if pinned(i) {
			target[i] = inks[idx[i]]
		} else {
			target[i] = srgbToYyCxCz([3]uint8{pix[3*i], pix[3*i+1], pix[3*i+2]})
		}
	}
	lumBlur, chromaBlur := gaussianBlur(eyeSigmaPx(dbsAlphaLum, d)), gaussianBlur(eyeSigmaPx(dbsAlphaChroma, d))
	cppLum, cppChroma := autocorrelate(&lumBlur), autocorrelate(&chromaBlur)
	cpp := [3]*kernel2D{&cppLum, &cppChroma, &cppChroma}

	cpe := make([][3]float64, n)
	e := make([]float64, n)
	for ch := range 3 {
		for i := range e {
			e[i] = inks[idx[i]][ch] - target[i][ch]
		}
		for i, v := range correlate(e, w, h, cpp[ch]) {
			cpe[i][ch] = v
		}
	}

	s := &dbsState{w, h, inks, idx, snap, cpe, &cppLum, &cppChroma}
	margin := max(cppLum.radius, cppChroma.radius) + 1
	side := max(dbsMinTile, 2*margin+1)
	cols, rows := (w+side-1)/side, (h+side-1)/side
	for range d.MaxPasses {
		var accepted atomic.Int64
		for _, ph := range [4][2]int{{0, 0}, {1, 0}, {0, 1}, {1, 1}} {
			var wg sync.WaitGroup
			for ty := ph[1]; ty < rows; ty += 2 {
				for tx := ph[0]; tx < cols; tx += 2 {
					wg.Go(func() {
						accepted.Add(int64(s.refineTile(tx*side, ty*side, min((tx+1)*side, w), min((ty+1)*side, h))))
					})
				}
			}
			wg.Wait()
		}
		if accepted.Load() == 0 {
			break
		}
	}
}
