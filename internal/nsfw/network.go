package nsfw

const panelWidth = 4

type workspace struct {
	pre      preprocessor
	pixels   cropPixels
	src, dst []float32
	shortcut []float32
	padded   []float32
	block    []float32
	products [panelWidth * blockWidth]float32
}

func (n *network) newWorkspace() *workspace {
	activation, shortcut, padded, block := 3*cropSize*cropSize, 0, 0, 0
	for _, l := range n.layers {
		side := l.inSize + 2*(l.k/2)
		activation = max(activation, l.out*l.outSize*l.outSize)
		if l.flags&flagSave != 0 {
			shortcut = max(shortcut, l.in*l.inSize*l.inSize)
		}
		padded = max(padded, l.in/l.groups*side*side)
		block = max(block, l.in/l.groups*l.k*l.k*blockWidth)
	}
	return &workspace{
		src:      make([]float32, activation),
		dst:      make([]float32, activation),
		shortcut: make([]float32, shortcut),
		padded:   make([]float32, padded),
		block:    make([]float32, block),
	}
}

func (n *network) forward(ws *workspace) [5]float32 {
	const plane = cropSize * cropSize
	for c := range 3 {
		mean, std := n.mean[c], n.std[c]
		ch := ws.src[c*plane:][:plane]
		for i, v := range ch {
			ch[i] = (v - mean) / std
		}
	}
	for i := range n.layers {
		l := &n.layers[i]
		if l.flags&flagPool != 0 {
			averagePool(ws.src, l.in, n.layers[i-1].outSize)
		}
		in := ws.src[:l.in*l.inSize*l.inSize]
		out := ws.dst[:l.out*l.outSize*l.outSize]
		if l.flags&flagSave != 0 {
			copy(ws.shortcut, in)
		}
		if l.groups > 1 {
			l.convDepthwise(ws, out, in)
		} else {
			l.convDense(ws, out, in)
		}
		if l.flags&flagAdd != 0 {
			for j, v := range ws.shortcut[:len(out)] {
				out[j] += v
			}
		}
		if l.flags&flagRelu != 0 {
			for j, v := range out {
				out[j] = max(v, 0)
			}
		}
		ws.src, ws.dst = ws.dst, ws.src
	}
	return [5]float32(ws.src[:5])
}

func averagePool(x []float32, channels, size int) {
	plane := size * size
	for c := range channels {
		var sum float32
		for _, v := range x[c*plane:][:plane] {
			sum += v
		}
		x[c] = sum / float32(plane)
	}
}

func pad(dst, src []float32, size, p int) {
	side := size + 2*p
	clear(dst[:p*side])
	clear(dst[(p+size)*side:][:p*side])
	for y := range size {
		row := dst[(p+y)*side:][:side]
		clear(row[:p])
		copy(row[p:], src[y*size:][:size])
		clear(row[p+size:])
	}
}

// A dense convolution is a matrix product between the input windows of
// blockWidth output pixels and panelWidth channels of weights.
func (l *layer) convDense(ws *workspace, dst, src []float32) {
	p := l.k / 2
	side := l.inSize + 2*p
	if p > 0 {
		for c := range l.in {
			pad(ws.padded[c*side*side:][:side*side], src[c*l.inSize*l.inSize:], l.inSize, p)
		}
		src = ws.padded
	}
	perOut := l.in * l.k * l.k
	plane := l.outSize * l.outSize
	block := ws.block[:perOut*blockWidth]
	acc := &ws.products
	for first := 0; first < plane; first += blockWidth {
		// The last block of an odd plane has one pixel. Ignore the other.
		width := min(blockWidth, plane-first)
		l.gather(block, src, first, width, side)
		for o := 0; o < l.out; o += panelWidth {
			channels := min(panelWidth, l.out-o)
			for j, b := range l.bias[o:][:channels] {
				for i := range blockWidth {
					acc[j*blockWidth+i] = b
				}
			}
			multiplyBlock(acc, block, l.weights[o*perOut:][:panelWidth*perOut])
			for j := range channels {
				copy(dst[(o+j)*plane+first:][:width], acc[j*blockWidth:])
			}
		}
	}
}

func (l *layer) gather(block, src []float32, first, width, side int) {
	for i := range width {
		oy, ox := (first+i)/l.outSize, (first+i)%l.outSize
		corner := (oy*side + ox) * l.stride
		at := i
		for c := range l.in {
			for ky := range l.k {
				for _, v := range src[(c*side+ky)*side+corner:][:l.k] {
					block[at] = v
					at += blockWidth
				}
			}
		}
	}
}

func (l *layer) convDepthwise(ws *workspace, dst, src []float32) {
	p := l.k / 2
	side := l.inSize + 2*p
	padded := ws.padded[:side*side]
	plane := l.outSize * l.outSize
	for c := range l.out {
		pad(padded, src[c*l.inSize*l.inSize:], l.inSize, p)
		w := l.weights[c*l.k*l.k:][:l.k*l.k]
		out := dst[c*plane:][:plane]
		for y := range l.outSize {
			row := out[y*l.outSize:][:l.outSize]
			in := padded[y*l.stride*side:]
			if l.k == 3 {
				depthwise3(row, in, side, l.stride, (*[9]float32)(w), l.bias[c])
			} else {
				depthwise5(row, in, side, l.stride, (*[25]float32)(w), l.bias[c])
			}
		}
	}
}

func depthwise3(dst, src []float32, side, stride int, w *[9]float32, bias float32) {
	r0, r1, r2 := src[:side], src[side:][:side], src[2*side:][:side]
	w0, w1, w2, w3, w4, w5, w6, w7, w8 := w[0], w[1], w[2], w[3], w[4], w[5], w[6], w[7], w[8]
	x := 0
	for i := range dst {
		a, b, c := r0[x:x+3:x+3], r1[x:x+3:x+3], r2[x:x+3:x+3]
		dst[i] = bias +
			(w0*a[0] + w1*a[1] + w2*a[2]) +
			(w3*b[0] + w4*b[1] + w5*b[2]) +
			(w6*c[0] + w7*c[1] + w8*c[2])
		x += stride
	}
}

func depthwise5(dst, src []float32, side, stride int, w *[25]float32, bias float32) {
	for i := range dst {
		dst[i] = bias
	}
	for ky := range 5 {
		r := src[ky*side:][:side]
		w0, w1, w2, w3, w4 := w[ky*5], w[ky*5+1], w[ky*5+2], w[ky*5+3], w[ky*5+4]
		x := 0
		for i := range dst {
			a := r[x : x+5 : x+5]
			dst[i] += (w0*a[0] + w1*a[1]) + (w2*a[2] + w3*a[3] + w4*a[4])
			x += stride
		}
	}
}
