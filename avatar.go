package main

import (
	"crypto/sha256"
	"fmt"
	"html/template"
	"net/url"
	"strings"
)

// Palette order is part of the stored format. C64 uses Colodore in VIC-II
// register order. Spectrum BRIGHT black is identical to normal black.
const (
	c64 = "000000 ffffff 813338 75cec8 8e3c97 56ac4d 2e2c9b edf171 8e5029 553800 c46c71 4a4a4a 7b7b7b a9ff9f 706deb b2b2b2"
	zx  = "000000 0000d7 d70000 d700d7 00d700 00d7d7 d7d700 d7d7d7 0000ff ff0000 ff00ff 00ff00 00ffff ffff00 ffffff"
)

var (
	avatarPalettes = map[byte][]string{'c': strings.Fields(c64), 'z': strings.Fields(zx)}
	avatarChange   = script("avatar", "authority")
)

// A palette byte and one hex digit per pixel. No image decoder, user
// markup, file metadata or arbitrary colors cross the server boundary.
func validAvatar(art string) bool {
	if len(art) != 257 {
		return false
	}
	colors := avatarPalettes[art[0]]
	if colors == nil {
		return false
	}
	valid := "0123456789abcdef"[:len(colors)]
	for i := 1; i < len(art); i++ {
		if strings.IndexByte(valid, art[i]) < 0 {
			return false
		}
	}
	return true
}

// The default is still a mirrored little alien keyed by username. It can
// be edited like any other drawing, but doesn't need a stored record.
func defaultAvatar(name string) string {
	hash := sha256.Sum256([]byte(name))
	theme := []string{"673", "417", "b3d", "27a", "81a", "6d3", "971", "4da"}[hash[0]%8]
	art := []byte("c" + strings.Repeat(theme[:1], 256))
	for y := 0; y < 10; y++ {
		for x := 0; x < 6; x++ {
			ink := theme[0]
			if hash[y+1]&(1<<x) != 0 || (y >= 2 && y <= 7 && x >= 1) {
				ink = theme[1]
			}
			switch {
			case y == 4 && (x == 2 || x == 3), y == 5 && x == 3, y == 7 && x == 5:
				ink = theme[0]
			case y == 6 && x == 2:
				ink = theme[2]
			}
			start := 1 + (y+3)*16
			art[start+x+2], art[start+13-x] = ink, ink
		}
	}
	return string(art)
}

// One path per color, coalescing horizontal runs. The only SVG inputs
// are integer coordinates and colors looked up in the fixed tables.
func avatar(name, art string) template.HTML {
	if !validAvatar(art) {
		art = defaultAvatar(name)
	}
	var paths [16]strings.Builder
	for i := 0; i < 256; {
		color := strings.IndexByte("0123456789abcdef", art[i+1])
		end := i + 1
		for end%16 != 0 && art[end+1] == art[i+1] {
			end++
		}
		fmt.Fprintf(&paths[color], "M%d %dh%d", i%16, i/16, end-i)
		i = end
	}
	var b strings.Builder
	b.WriteString(`<svg class="avatar" aria-hidden="true" viewBox="0 0 16 16" shape-rendering="crispEdges"><g transform="translate(0 .5)">`)
	for i, hex := range avatarPalettes[art[0]] {
		if paths[i].Len() != 0 {
			fmt.Fprintf(&b, `<path stroke="#%s" d="%s"/>`, hex, paths[i].String())
		}
	}
	b.WriteString(`</g></svg>`)
	return template.HTML(b.String())
}

func (q *request) changeAvatar(f url.Values) error {
	action, target, art := f.Get("action"), q.viewer(), f.Get("art")

	switch action {
	case "save":
		if !validAvatar(art) {
			return bad("Choose a 16 × 16 drawing in one of the two palettes.")
		}
		if art == defaultAvatar(target) {
			art = ""
		}
	case "lock", "unlock":
		target = f.Get("name")
		if !q.User.Mod || !username.MatchString(target) || target == q.viewer() {
			return missing()
		}
	default:
		return bad("Invalid avatar action.")
	}
	if _, err := q.run(avatarChange, action, q.viewer(), target, art, f.Get("previous")); err != nil {
		return err
	}
	if action == "save" {
		q.w.WriteHeader(204)
		return nil
	}
	return q.redirect("/u/" + target)
}
