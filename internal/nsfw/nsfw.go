// Package nsfw scores pictures with a MobileNetV4 conv small.
package nsfw

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"sync"
)

// The parser trusts this exact file.
const weightsSum = "b29cb8801eee6f38502b23ecf1fb1cdcaac823dab80ffded5152635b97b42c22"

// Scores add up to 1, or are all zero for a picture of a single color.
type Scores struct {
	Drawings, Hentai, Neutral, Porn, Sexy float32
}

type Detector struct {
	net  *network
	pool sync.Pool
}

func New(path string) (*Detector, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if fmt.Sprintf("%x", sha256.Sum256(data)) != weightsSum {
		return nil, errors.New("wrong or damaged weights")
	}
	d := &Detector{net: parseNetwork(data)}
	d.pool.New = func() any { return d.net.newWorkspace() }
	return d, nil
}

// Classify looks at the center of the picture, or at all of it when the
// center is a single color.
func (d *Detector) Classify(img image.Image) Scores {
	ws := d.pool.Get().(*workspace)
	defer d.pool.Put(ws)
	ws.pre.run(img, centerView(img.Bounds()), &ws.pixels)
	if ws.pixels.uniform() {
		ws.pre.run(img, wholeView, &ws.pixels)
		if ws.pixels.uniform() {
			return Scores{}
		}
	}
	return softmax(d.net.logits(ws))
}

func (n *network) logits(ws *workspace) [5]float32 {
	toTensor(&ws.pixels, ws.src)
	return n.forward(ws)
}

func softmax(logits [5]float32) Scores {
	top := max(logits[0], logits[1], logits[2], logits[3], logits[4])
	var p [5]float64
	var sum float64
	for i, v := range logits {
		p[i] = math.Exp(float64(v - top))
		sum += p[i]
	}
	f := func(i int) float32 { return float32(p[i] / sum) }
	return Scores{f(0), f(1), f(2), f(3), f(4)}
}
