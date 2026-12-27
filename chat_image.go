package main

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"log"
	"mime/multipart"
	"time"

	"github.com/gomodule/redigo/redis"

	"macchinazero.com/internal/nsfw"
)

const (
	chatUploadLimit    = 512 << 10 // Entire multipart body, including the caption.
	chatSensitiveScore = 0.60      // Porn + hentai + sexy.
	chatFilterSlots    = 4
	chatFilterWait     = 2 * time.Second
)

type chatPicture struct {
	width, height int
	sensitive     bool
	full, thumb   []byte
}

// Nil without a model: no picture starts blurred.
type chatFilter struct {
	score func(image.Image) float32
	slots chan struct{}
	wait  time.Duration
}

func newChatFilter(path string) (*chatFilter, error) {
	if path == "" {
		return nil, nil
	}
	detector, err := nsfw.New(path)
	if err != nil {
		return nil, err
	}
	return &chatFilter{slots: make(chan struct{}, chatFilterSlots), wait: chatFilterWait,
		score: func(img image.Image) float32 {
			v := detector.Classify(img)
			return v.Porn + v.Hentai + v.Sexy
		}}, nil
}

// When in doubt, blur. A late classification keeps its slot until it ends,
// so timeouts cannot pile up work.
func (f *chatFilter) sensitive(img image.Image) bool {
	if f == nil {
		return false
	}
	timeout := time.After(f.wait)
	select {
	case f.slots <- struct{}{}:
	case <-timeout:
		return true
	}
	result := make(chan bool, 1)
	go func() {
		blur := true
		defer func() {
			if err := recover(); err != nil {
				log.Printf("Chat picture filter: %v", err)
			}
			<-f.slots
			result <- blur
		}()
		blur = !(f.score(img) < chatSensitiveScore) // NaN too.
	}()
	select {
	case blur := <-result:
		return blur
	case <-timeout:
		return true
	}
}

func invalidChatImage() error {
	return bad("Use one image up to 1024 pixels per side.")
}

// The browser has already scaled and oriented the picture. Check the header
// before allocating pixels, then encode from pixels only (no EXIF or filename).
func readChatImage(file *multipart.FileHeader, filter *chatFilter) (chatPicture, error) {
	var pic chatPicture
	src, err := file.Open()
	if err != nil {
		return pic, err
	}
	defer src.Close()
	cfg, err := jpeg.DecodeConfig(src)
	if err != nil || min(cfg.Width, cfg.Height) < 1 || max(cfg.Width, cfg.Height) > 1024 {
		return pic, invalidChatImage()
	}
	if _, err := src.Seek(0, 0); err != nil {
		return pic, err
	}
	img, err := jpeg.Decode(src)
	if err != nil {
		return pic, invalidChatImage()
	}
	pic.width, pic.height = cfg.Width, cfg.Height
	pic.sensitive = filter.sensitive(img)
	// Bound the worst case even if all 1,000 messages contain photos.
	pic.full = chatJPEG(img, 126<<10, 88)
	if len(pic.full) == 0 {
		return pic, invalidChatImage()
	}
	if max(pic.width, pic.height) <= 288 && len(pic.full) <= 15<<10 {
		pic.thumb = pic.full
		return pic, nil
	}
	pic.thumb = chatJPEG(chatThumbnail(img.(image.RGBA64Image)), 15<<10, 80)
	if len(pic.thumb) == 0 {
		return pic, invalidChatImage()
	}
	return pic, nil
}

func chatJPEG(img image.Image, limit, quality int) []byte {
	var buf bytes.Buffer
	for ; quality > 0; quality -= 20 {
		buf.Reset()
		if jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}) != nil {
			return nil
		}
		if buf.Len() <= limit {
			return buf.Bytes()
		}
	}
	return nil
}

// Average each source rectangle once. JPEG decoding gives a zero-based image.
func chatThumbnail(src image.RGBA64Image) image.Image {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	long := max(288, w, h)
	tw, th := max(1, w*288/long), max(1, h*288/long)
	dst := image.NewRGBA(image.Rect(0, 0, tw, th))
	for y := range th {
		for x := range tw {
			var r, g, b, n uint32
			for sy := y * h / th; sy < (y+1)*h/th; sy++ {
				for sx := x * w / tw; sx < (x+1)*w/tw; sx++ {
					pixel := src.RGBA64At(sx, sy)
					r, g, b, n = r+uint32(pixel.R), g+uint32(pixel.G), b+uint32(pixel.B), n+1
				}
			}
			dst.SetRGBA(x, y, color.RGBA{uint8(r / n >> 8), uint8(g / n >> 8), uint8(b / n >> 8), 255})
		}
	}
	return dst
}

func (q *request) chatImage(id string) error {
	if !chatID.MatchString(id) {
		return missing()
	}
	if _, err := q.chatAccess("-", "image", ""); err != nil {
		return err
	}
	field := "thumb"
	if q.r.URL.RawQuery == "full=1" {
		field = "image"
	}
	c := q.room.pool.Get()
	data, err := redis.Bytes(c.Do("HGET", q.prefix+"chat:"+id, field))
	c.Close()
	if err == redis.ErrNil {
		return missing()
	}
	if err != nil {
		return err
	}
	q.w.Header().Set("Content-Type", "image/jpeg")
	q.w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	_, err = q.w.Write(data)
	return err
}
