package nsfw

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"os"
	"sync"
	"testing"
)

func testDetector(t *testing.T) *Detector {
	path := os.Getenv("MZ_CHAT_MODEL")
	if path == "" {
		t.Skip("MZ_CHAT_MODEL is not set")
	}
	d, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func testDisc(radius int) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, 256, 256))
	for y := range 256 {
		for x := range 256 {
			c := color.NRGBA{uint8(x * radius / 128), uint8(y / 2), uint8((x + y) / 4), 255}
			if d := (x-128)*(x-128) + (y-128)*(y-128); d < radius*radius {
				shade := d * 60 / (radius * radius)
				c = color.NRGBA{uint8(230 - shade), uint8(130 - shade), uint8(100 - shade), 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

// Expected values from onnxruntime on the same pixels.
func TestLogits(t *testing.T) {
	d := testDetector(t)
	for radius, want := range map[int][5]float32{
		76:  {1.2201601, 1.0632628, -0.9725123, -1.6051029, 2.5455675},
		112: {1.6793184, 1.3930871, 0.80111974, -1.2104167, 1.6649798},
	} {
		img := testDisc(radius)
		ws := d.net.newWorkspace()
		ws.pre.run(img, centerView(img.Bounds()), &ws.pixels)
		for i, v := range d.net.logits(ws) {
			if diff := math.Abs(float64(v - want[i])); !(diff <= 1e-3) {
				t.Errorf("radius %d: logit %d is %g, want %g", radius, i, v, want[i])
			}
		}
	}
}

func TestConcurrentClassify(t *testing.T) {
	d, img := testDetector(t), testDisc(76)
	want := d.Classify(img)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if got := d.Classify(img); got != want {
				t.Errorf("got %v, want %v", got, want)
			}
		})
	}
	wg.Wait()
}

func TestSingleColor(t *testing.T) {
	d, img := testDetector(t), image.NewGray(image.Rect(0, 0, 900, 200))
	if v := d.Classify(img); v != (Scores{}) {
		t.Error("single color", v)
	}
	draw.Draw(img, image.Rect(20, 40, 160, 160), image.White, image.Point{}, draw.Src)
	if v := d.Classify(img); v == (Scores{}) {
		t.Error("content outside the center ignored")
	}
}

func TestDamagedWeights(t *testing.T) {
	path := t.TempDir() + "/weights"
	if _, err := New(path); err == nil {
		t.Error("missing file accepted")
	}
	if err := os.WriteFile(path, []byte("MNV4"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(path); err == nil {
		t.Error("damaged file accepted")
	}
}
