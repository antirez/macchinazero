package nsfw

import (
	"image"
	"image/draw"
	"math"
)

const (
	resizeSize = 256
	cropSize   = 224
	coeffBits  = 22

	uniformDelta = 8
	uniformShare = 0.005 // Pixels allowed to differ from the main color.
)

type cropPixels [cropSize * cropSize * 3]uint8

// Same fixed-point bicubic filter as Pillow, which the model expects.
type preprocessor struct {
	xs, ys filter
	mid    []uint8
}

type filter struct {
	taps  int
	start [cropSize]int
	count [cropSize]int
	coeff []int32
	tmp   []float64
}

func bicubic(x float64) float64 {
	const a = -0.5
	x = math.Abs(x)
	if x < 1 {
		return ((a+2)*x-(a+3))*x*x + 1
	}
	if x < 2 {
		return (((x-5)*x+8)*x - 4) * a
	}
	return 0
}

func (f *filter) setup(in, out, first int) {
	scale := float64(in) / float64(out)
	stretch := max(scale, 1)
	support := 2 * stretch
	f.taps = int(math.Ceil(support))*2 + 1
	f.coeff = resized(f.coeff, f.taps*cropSize)
	f.tmp = resized(f.tmp, f.taps)
	inv := 1 / stretch
	for i := range cropSize {
		center := (float64(first+i) + 0.5) * scale
		lo := max(int(center-support+0.5), 0)
		n := min(int(center+support+0.5), in) - lo
		var sum float64
		for j := range n {
			w := bicubic((float64(lo+j) - center + 0.5) * inv)
			f.tmp[j] = w
			sum += w
		}
		dst := f.coeff[i*f.taps:]
		for j := range n {
			w := f.tmp[j]
			if sum != 0 {
				w /= sum
			}
			dst[j] = int32(math.Round(w * (1 << coeffBits)))
		}
		f.start[i], f.count[i] = lo, n
	}
}

func resized[T any](s []T, n int) []T {
	if cap(s) < n {
		return make([]T, n)
	}
	return s[:n]
}

func clip8(v int32) uint8 { return uint8(min(max(v>>coeffBits, 0), 255)) }

// A crop at (x, y) of the image scaled to w x h.
type view struct{ w, h, x, y int }

var wholeView = view{w: cropSize, h: cropSize}

// The model expects the short side at 256, then the center.
func centerView(b image.Rectangle) view {
	w, h := resizeSize, resizeSize
	if b.Dx() <= b.Dy() {
		h = int(resizeSize * int64(b.Dy()) / int64(b.Dx()))
	} else {
		w = int(resizeSize * int64(b.Dx()) / int64(b.Dy()))
	}
	center := func(n int) int { return int(math.RoundToEven(float64(n-cropSize) / 2)) }
	return view{w, h, center(w), center(h)}
}

func (p *preprocessor) run(img image.Image, v view, dst *cropPixels) {
	b := img.Bounds()
	p.xs.setup(b.Dx(), v.w, v.x)
	p.ys.setup(b.Dy(), v.h, v.y)
	row := image.NewRGBA(image.Rect(0, 0, b.Dx(), 1))

	const last, stride = cropSize - 1, cropSize * 3
	y0, y1 := p.ys.start[0], p.ys.start[last]+p.ys.count[last]
	p.mid = resized(p.mid, (y1-y0)*stride)
	for y := y0; y < y1; y++ {
		draw.Draw(row, row.Rect, img, b.Min.Add(image.Pt(0, y)), draw.Src)
		p.xs.horizontal(p.mid[(y-y0)*stride:][:stride], row.Pix)
	}
	for y := range cropSize {
		p.ys.vertical(dst[y*stride:][:stride], p.mid[(p.ys.start[y]-y0)*stride:], y)
	}
}

func (f *filter) horizontal(dst, src []uint8) {
	for i := range cropSize {
		n := f.count[i]
		coeff := f.coeff[i*f.taps:][:n]
		px := src[f.start[i]*4:][:n*4]
		r, g, b := int32(1<<(coeffBits-1)), int32(1<<(coeffBits-1)), int32(1<<(coeffBits-1))
		for _, c := range coeff {
			if len(px) < 4 {
				break
			}
			r += int32(px[0]) * c
			g += int32(px[1]) * c
			b += int32(px[2]) * c
			px = px[4:]
		}
		d := dst[i*3:][:3]
		d[0], d[1], d[2] = clip8(r), clip8(g), clip8(b)
	}
}

func (f *filter) vertical(dst, src []uint8, y int) {
	var acc [cropSize * 3]int32
	for i := range acc {
		acc[i] = 1 << (coeffBits - 1)
	}
	for j, c := range f.coeff[y*f.taps:][:f.count[y]] {
		row := src[j*len(acc):][:len(acc)]
		for i, v := range row {
			acc[i] += int32(v) * c
		}
	}
	for i, v := range acc {
		dst[i] = clip8(v)
	}
}

func (px *cropPixels) uniform() bool {
	const pixels = cropSize * cropSize
	var hist [3][256]int
	for i := 0; i < len(px); i += 3 {
		hist[0][px[i]]++
		hist[1][px[i+1]]++
		hist[2][px[i+2]]++
	}
	var median [3]int
	for c := range hist {
		for seen := hist[c][0]; seen <= pixels/2; seen += hist[c][median[c]] {
			median[c]++
		}
	}
	different := 0
	for i := 0; i < len(px); i += 3 {
		for c, m := range median {
			if d := int(px[i+c]) - m; d > uniformDelta || d < -uniformDelta {
				different++
				break
			}
		}
	}
	return float64(different) < uniformShare*pixels
}

func toTensor(px *cropPixels, dst []float32) {
	const plane = cropSize * cropSize
	r, g, b := dst[:plane], dst[plane:][:plane], dst[2*plane:][:plane]
	for i := range plane {
		s := px[i*3 : i*3+3]
		r[i] = float32(s[0]) / 255
		g[i] = float32(s[1]) / 255
		b[i] = float32(s[2]) / 255
	}
}
