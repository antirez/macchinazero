package main

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"mime/multipart"

	"github.com/gomodule/redigo/redis"
)

const chatUploadLimit = 512 << 10 // Entire multipart body, including the caption.

type chatPicture struct {
	width, height int
	full, thumb   []byte
}

func invalidChatImage() error {
	return bad("Use one image up to 1024 pixels per side.")
}

// The browser has already scaled and oriented the picture. Check the header
// before allocating pixels, then encode from pixels only (no EXIF or filename).
func readChatImage(file *multipart.FileHeader) (chatPicture, error) {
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
