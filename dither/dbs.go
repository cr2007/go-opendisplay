package dither

import "math"

// Colour Direct Binary Search refinement, ported from dbs.rs (itself derived from
// OpenDithering's dbs.ts by Guy Sie, MIT License).
//
// The Rust code runs the tiles of one checkerboard phase in parallel on private copies.
// Tiles of one phase never touch each other's data, so running them one by one in tile
// order on the shared buffers gives the same result.

// Kolpatzik and Bouman CSF decay constants for luminance and chrominance.
const (
	dbsAlphaLum    = 0.193
	dbsAlphaChroma = 0.419
	dbsTruncation  = 2.5
	dbsMinTile     = 64
	dbsEps         = 1e-9
	// Rust f64::to_degrees multiplies by this literal.
	radToDeg = 57.2957795130823208767981548141051703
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
	for y := range h {
		for x := range w {
			s := 0.0
			for dy := max(-r, -y); dy <= min(r, h-1-y); dy++ {
				base := (y+dy)*w + x
				for dx := max(-r, -x); dx <= min(r, w-1-x); dx++ {
					s += float64(c.at(dx, dy) * e[base+dx])
				}
			}
			out[y*w+x] = s
		}
	}
	return out
}

// dbsRefine refines idx in place. Pixels with a snap entry stay pinned.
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

	// addKernel adds a[ch]*k(. - m) to c_pe over the footprint of k, clipped to the image.
	addKernel := func(k *kernel2D, mx, my int, chans []int, a [3]float64) {
		r := k.radius
		for y := max(0, my-r); y <= min(h-1, my+r); y++ {
			for x := max(0, mx-r); x <= min(w-1, mx+r); x++ {
				kv := k.at(x-mx, y-my)
				for _, ch := range chans {
					cpe[y*w+x][ch] += float64(a[ch] * kv)
				}
			}
		}
	}
	addKernels := func(x, y int, a [3]float64) {
		addKernel(&cppLum, x, y, []int{0}, a)
		addKernel(&cppChroma, x, y, []int{1, 2}, a)
	}
	cpp0 := [3]float64{cppLum.at(0, 0), cppChroma.at(0, 0), cppChroma.at(0, 0)}
	neighbours := [8][2]int{{-1, -1}, {0, -1}, {1, -1}, {-1, 0}, {1, 0}, {-1, 1}, {0, 1}, {1, 1}}

	refineTile := func(x0, y0, x1, y1 int) int {
		accepted := 0
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				m := y*w + x
				if pinned(m) {
					continue
				}
				k := int(idx[m])
				c := cpe[m]
				bestDE, toggle, swap := -dbsEps, -1, -1
				for j := range inks {
					if j == k {
						continue
					}
					de := 0.0
					for ch := range 3 {
						a := inks[j][ch] - inks[k][ch]
						de += float64(float64(cpp0[ch]*a)*a) + float64(float64(2.0*a)*c[ch])
					}
					if de < bestDE {
						bestDE, toggle = de, j
					}
				}
				for ni, nb := range neighbours {
					nx, ny := x+nb[0], y+nb[1]
					if nx < 0 || nx >= w || ny < 0 || ny >= h {
						continue
					}
					nm := ny*w + nx
					kn := int(idx[nm])
					if kn == k || pinned(nm) {
						continue
					}
					de := 0.0
					for ch := range 3 {
						a := inks[kn][ch] - inks[k][ch]
						de += float64(float64(float64(2.0*a)*a)*(cpp0[ch]-cpp[ch].at(nb[0], nb[1]))) +
							float64(float64(2.0*a)*(c[ch]-cpe[nm][ch]))
					}
					if de < bestDE {
						bestDE, toggle, swap = de, -1, ni
					}
				}
				switch {
				case swap >= 0:
					nx, ny := x+neighbours[swap][0], y+neighbours[swap][1]
					nm := ny*w + nx
					kn := idx[nm]
					var a, na [3]float64
					for ch := range 3 {
						a[ch] = inks[kn][ch] - inks[k][ch]
						na[ch] = -a[ch]
					}
					addKernels(x, y, a)
					addKernels(nx, ny, na)
					idx[m], idx[nm] = kn, idx[m]
				case toggle >= 0:
					var a [3]float64
					for ch := range 3 {
						a[ch] = inks[toggle][ch] - inks[k][ch]
					}
					addKernels(x, y, a)
					idx[m] = uint8(toggle)
				default:
					continue
				}
				accepted++
			}
		}
		return accepted
	}

	margin := max(cppLum.radius, cppChroma.radius) + 1
	side := max(dbsMinTile, 2*margin+1)
	cols, rows := (w+side-1)/side, (h+side-1)/side
	for range d.MaxPasses {
		accepted := 0
		for _, ph := range [4][2]int{{0, 0}, {1, 0}, {0, 1}, {1, 1}} {
			for ty := ph[1]; ty < rows; ty += 2 {
				for tx := ph[0]; tx < cols; tx += 2 {
					accepted += refineTile(tx*side, ty*side, min((tx+1)*side, w), min((ty+1)*side, h))
				}
			}
		}
		if accepted == 0 {
			break
		}
	}
}
