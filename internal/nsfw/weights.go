package nsfw

import (
	"encoding/binary"
	"math"
)

const (
	flagRelu = 1 << iota
	flagSave // Keep the input as the block's shortcut.
	flagAdd
	flagPool // Average each channel first.
)

type layer struct {
	in, out, groups int
	k, stride       int
	flags           int
	inSize, outSize int
	weights         []float32
	bias            []float32
}

type network struct {
	mean, std []float32
	layers    []layer
}

// The file is little endian: a 12 byte header, the layer count, mean
// and std, then for each layer six integers, the weights and the bias.
func parseNetwork(data []byte) *network {
	u32 := func() int {
		v := binary.LittleEndian.Uint32(data)
		data = data[4:]
		return int(v)
	}
	floats := func(n int) []float32 {
		v := make([]float32, n)
		for i := range v {
			v[i] = math.Float32frombits(uint32(u32()))
		}
		return v
	}
	data = data[12:]
	n := &network{layers: make([]layer, u32()), mean: floats(3), std: floats(3)}
	size := cropSize
	for i := range n.layers {
		l := &n.layers[i]
		l.in, l.out, l.groups, l.k, l.stride, l.flags = u32(), u32(), u32(), u32(), u32(), u32()
		if l.flags&flagPool != 0 {
			size = 1
		}
		l.inSize = size
		size = (size+2*(l.k/2)-l.k)/l.stride + 1
		l.outSize = size
		l.weights = floats(l.out * l.in / l.groups * l.k * l.k)
		l.bias = floats(l.out)
		if l.groups == 1 {
			l.weights = l.panels()
		}
	}
	return n
}

// Interleave the weights in the order multiplyBlock reads them.
func (l *layer) panels() []float32 {
	perOut := l.in * l.k * l.k
	p := make([]float32, (l.out+panelWidth-1)/panelWidth*panelWidth*perOut)
	for i, w := range l.weights {
		o, j := i/perOut, i%perOut
		p[o/panelWidth*panelWidth*perOut+j*panelWidth+o%panelWidth] = w
	}
	return p
}
