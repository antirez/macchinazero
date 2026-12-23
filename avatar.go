package main

import (
	"bytes"
	"crypto/sha256"
	"html/template"
	"net/url"
	"strconv"
	"strings"

	"github.com/gomodule/redigo/redis"
)

// Palette order is part of the stored format. C64 uses Colodore in VIC-II
// register order. Spectrum BRIGHT black is identical to normal black.
const (
	c64 = "000000 ffffff 813338 75cec8 8e3c97 56ac4d 2e2c9b edf171 8e5029 553800 c46c71 4a4a4a 7b7b7b a9ff9f 706deb b2b2b2"
	zx  = "000000 0000d7 d70000 d700d7 00d700 00d7d7 d7d700 d7d7d7 0000ff ff0000 ff00ff 00ff00 00ffff ffff00 ffffff"
)

// Outside the community name grammar. Only the avatar editor can post here.
const paradeSub = "_parade"

var (
	paradeUpgrade  = script("parade_upgrade", "front", "publication", "parade_store")
	avatarPalettes = map[byte][]string{'c': strings.Fields(c64), 'z': strings.Fields(zx)}
	avatarChange   = script("avatar", "authority", "restrictions", "front", "publication", "parade_store", "remove_drawing")
)

// A value outside both palettes marks an invalid or non-hex digit.
var paletteIndex = func() [256]byte {
	var table [256]byte
	for i := range table {
		table[i] = 255
	}
	for i, c := range "0123456789abcdef" {
		table[c] = byte(i)
	}
	return table
}()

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
	limit := byte(len(colors))
	for i := 1; i < len(art); i++ {
		if paletteIndex[art[i]] >= limit {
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
	var art [257]byte
	art[0] = 'c'
	for i := 1; i < len(art); i++ {
		art[i] = theme[0]
	}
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
	return string(art[:])
}

// All possible starts of a horizontal run in a 16 by 16 drawing.
var avatarMoves = func() [256]string {
	var m [256]string
	for i := range m {
		m[i] = "M" + strconv.Itoa(i%16) + " " + strconv.Itoa(i/16) + "h"
	}
	return m
}()

// One path per color, coalescing horizontal runs. The only SVG inputs
// are integer coordinates and colors looked up in the fixed tables.
func avatar(name, art string) template.HTML {
	var out bytes.Buffer
	writeAvatar(&out, name, art)
	return template.HTML(out.String())
}

func writeAvatar(b *bytes.Buffer, name, art string) {
	if !validAvatar(art) {
		art = defaultAvatar(name)
	}
	// Most colors fit in the local scratch space. A dithered image can
	// have many short runs of one color, so let append grow as needed.
	var scratch [16][128]byte
	var paths [16][]byte
	for i := range paths {
		paths[i] = scratch[i][:0]
	}
	for i := 0; i < 256; {
		color := paletteIndex[art[i+1]]
		end := i + 1
		for end%16 != 0 && art[end+1] == art[i+1] {
			end++
		}
		path := append(paths[color], avatarMoves[i]...)
		paths[color] = append(path, strconv.Itoa(end-i)...)
		i = end
	}
	total := 130
	for i := range paths {
		if len(paths[i]) != 0 {
			total += len(paths[i]) + 35
		}
	}
	b.Grow(total)
	b.WriteString(`<svg class="avatar" aria-hidden="true" viewBox="0 0 16 16" shape-rendering="crispEdges"><g transform="translate(0 .5)">`)
	for i, hex := range avatarPalettes[art[0]] {
		if len(paths[i]) != 0 {
			b.WriteString(`<path stroke="#`)
			b.WriteString(hex)
			b.WriteString(`" d="`)
			b.Write(paths[i])
			b.WriteString(`"/>`)
		}
	}
	b.WriteString(`</g></svg>`)
}

// Keep private pixels out of the account hash loaded for public profiles
// and every authenticated request. Only the owner editor and export need them.
func (q *request) avatarDraft() (string, error) {
	art, err := redis.String(q.do("GET", q.prefix+"avatar-draft:"+q.viewer()))
	if err == redis.ErrNil {
		return "", nil
	}
	return art, err
}

func (q *request) changeAvatar(f url.Values) error {
	action, actor := f.Get("action"), q.viewer()
	switch action {
	case "save", "publish":
		art := f.Get("art")
		if !validAvatar(art) {
			return bad("Choose a 16 × 16 drawing in one of the two palettes.")
		}
		var caption string
		if action == "publish" {
			caption = strings.TrimSpace(f.Get("caption"))
			if caption != "" && !validText(caption, 140) {
				return bad("Use up to 140 characters for your caption.")
			}
		}
		if _, err := q.run(avatarChange, action, actor, actor, art, f.Get("version"), caption, defaultAvatar(actor)); err != nil {
			return err
		}
		q.w.WriteHeader(204)
		return nil
	case "lock", "unlock":
		target := f.Get("name")
		if !q.User.Mod || !username.MatchString(target) || target == actor {
			return missing()
		}
		if _, err := q.run(avatarChange, action, actor, target, "", f.Get("previous")); err != nil {
			return err
		}
		return q.redirect("/u/" + target)
	default:
		return bad("Invalid avatar action.")
	}
}
