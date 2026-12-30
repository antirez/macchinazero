package miniere

import "math"

// A rope is a movement, never a weapon. The client predicts the ride locally
// and submits just the aim and one control byte per 60 Hz tick. The server
// finds the anchor and replays every tick, including the free fall on release.
type RopeSpan struct {
	Anchor         Point
	Start, Release int // Half-open interval in Shot.Route.
}

type Rope struct {
	Anchor  Point
	Release int        // First detached frame in Shot.Route.
	Spans   []RopeSpan `json:",omitempty"`
}

const RopeTicks = 360
const maxRopeRehooks = 16

func (b *Board) anchor(x, y, dx, dy int) Point {
	if dx < -1024 || dx > 1024 || dy < -1024 || dy >= 0 {
		return Point{}
	}
	n := max(abs(dx), -dy)
	for t := 1; t <= 220; t++ {
		u := x + int(math.Floor(float64(t*dx)/float64(n)+.5))
		v := y + int(math.Floor(float64(t*dy)/float64(n)+.5))
		if u < 0 || u >= Width || v < 0 {
			return Point{}
		}
		if b.Rock[u].solid(v) {
			if y-v < 5 || t < 8 {
				return Point{}
			}
			return Point{u, v}
		}
	}
	return Point{}
}

func (b *Board) ropeFree(x, y int) bool {
	if x < 5 || x >= Width-5 || y < 11 || b.occupied(x, y) {
		return false
	}
	for i := 1; i <= 8; i++ {
		if b.Rock[x].solid(y - i) {
			return false
		}
	}
	return true
}

// Quantize after every tick to keep predictions identical across browsers.
// Positions use the miner's feet, tension acts on the belt four units above.
func ropeRound(x float64) float64 { return math.Floor(x*1000+.5) / 1000 }

type swing struct {
	pos, anchor          Point
	x, y, vx, vy, length float64
}

// Re-hooking changes only the constraint, not the miner's momentum.
func (s *swing) attach(a Point) {
	s.anchor = a
	dx, dy := s.x-float64(a[0]), s.y-4-float64(a[1])
	s.length = math.Max(7, math.Sqrt(dx*dx+dy*dy)-2)
}

func (s *swing) tick(b *Board, key int, attached bool) bool {
	pos, anchor := &s.pos, s.anchor
	x, y := s.x, s.y
	u, v := s.vx*.994, s.vy+.105
	if attached {
		s.length = math.Max(7, math.Min(220, s.length+.72*float64(key/3-1)))
		u += .087 * float64(key%3-1)
		dx, dy := x+u-float64(anchor[0]), y+v-4-float64(anchor[1])
		d := math.Sqrt(dx*dx + dy*dy)
		if d > s.length {
			u -= dx * (1 - s.length/d)
			v -= dy * (1 - s.length/d)
		}
	}
	u, v = limit(u, 3.8), limit(v, 4.2)
	for range 5 {
		nx, ny := x+u/5, y+v/5
		a, c := int(math.Floor(nx+.5)), int(math.Floor(ny+.5))
		if b.ropeFree(a, pos[1]) {
			x = nx
			pos[0] = a
		} else {
			u = 0
		}
		if b.ropeFree(pos[0], c) {
			y = ny
			pos[1] = c
		} else {
			v = 0
		}
		if pos[1] >= b.Lava {
			return true
		}
		if !attached && v >= 0 && b.Rock[pos[0]].solid(pos[1]) {
			return true
		}
	}
	// A helmet is not a floor. Slide to the nearer side on a vertical
	// landing instead of balancing in midair until the replay times out.
	if !attached && v == 0 {
		if m := b.minerAt(b.Active, pos[0], pos[1]+1); m != nil {
			dir := 1
			if pos[0] < m.X {
				dir = -1
			}
			if b.ropeFree(pos[0]+dir, pos[1]) {
				pos[0] += dir
				x = float64(pos[0])
			}
		}
	}
	s.x, s.y, s.vx, s.vy = ropeRound(x), ropeRound(y), ropeRound(u), ropeRound(v)
	return false
}

func (b *Board) Swing(x, dx, dy int, keys string) (Shot, bool) {
	return b.SwingChain(x, dx, dy, keys, nil)
}

// Keys 0–8 retain their original meaning. A 9 marks an intermediate
// detached tick. Each subsequent transition from 9 to 0–8 consumes one
// cast direction. The final fall is implicit, just as in Swing.
func (b *Board) SwingChain(x, dx, dy int, keys string, casts []Point) (Shot, bool) {
	var s Shot
	if b.Reason != "" || b.Jumped || x < b.Left || x > b.Right || len(keys) == 0 || len(keys) > RopeTicks || len(casts) > maxRopeRehooks {
		return s, false
	}
	if keys[0] == '9' || keys[len(keys)-1] == '9' {
		return s, false
	}
	n, gap := 0, 0
	for i := range len(keys) {
		if keys[i] < '0' || keys[i] > '9' {
			return s, false
		}
		if keys[i] == '9' {
			gap++
			if gap >= 150 {
				return s, false
			}
		} else if gap > 0 {
			n++
			gap = 0
		}
	}
	if n != len(casts) {
		return s, false
	}
	y := b.Walk[x-b.Left]
	a := b.anchor(x, y-4, dx, dy)
	if a == (Point{}) {
		return s, false
	}
	s.X = x
	s.Shooter = b.Active
	s.Route = b.walkTo(x)
	s.Takeoff = len(s.Route)
	s.Rope = &Rope{Anchor: a, Release: s.Takeoff + len(keys)}
	ride := swing{pos: Point{x, y}, x: float64(x), y: float64(y), vy: -1.6}
	ride.attach(a)
	attached, cast := true, 0
	spans := []RopeSpan{{Anchor: a, Start: s.Takeoff}}
	for i := 0; i < len(keys)+150; i++ {
		on := i < len(keys) && keys[i] != '9'
		frame := s.Takeoff + i
		if attached && !on {
			spans[len(spans)-1].Release = frame
		} else if !attached && on {
			dir := casts[cast]
			cast++
			a = b.anchor(ride.pos[0], ride.pos[1]-4, dir[0], dir[1])
			if a == (Point{}) {
				return Shot{}, false
			}
			ride.attach(a)
			spans = append(spans, RopeSpan{Anchor: a, Start: frame})
		}
		attached = on
		key := 4
		if on {
			key = int(keys[i]) - '0'
		}
		done := ride.tick(b, key, attached)
		s.Route = append(s.Route, ride.pos)
		if !done {
			continue
		}
		// A chain cannot include casts or controls after landing.
		if len(casts) > 0 && i < len(keys)-1 {
			return Shot{}, false
		}
		s.Landing = len(s.Route)
		if attached {
			spans[len(spans)-1].Release = s.Landing
		}
		s.Rope.Release = spans[0].Release
		if len(spans) > 1 {
			s.Rope.Spans = spans
		}
		m := &b.Miners[b.Active]
		m.X, m.Y = ride.pos[0], ride.pos[1]
		if m.Y >= b.Lava {
			m.HP = 0
			b.next()
		} else {
			b.Jumped = true
			b.paths()
		}
		return s, true
	}
	return Shot{}, false
}

// A clean shot leaves the shooter a short walk on the altered terrain.
// Build a fresh walking range so a new crater or another miner blocks escape.
func (b Board) RetreatRange(i int) (int, []int) {
	b.Active = i
	b.paths()
	x := b.Miners[i].X
	lo, hi := max(b.Left, x-18), min(b.Right, x+18)
	return lo, b.Walk[lo-b.Left : hi-b.Left+1]
}

func (b *Board) Retreat(i, x int) []Point {
	mover := *b
	mover.Active = i
	mover.Left, mover.Walk = b.RetreatRange(i)
	if x < mover.Left || x >= mover.Left+len(mover.Walk) {
		return nil
	}
	path := mover.walkTo(x)
	b.Miners[i].X = x
	b.Miners[i].Y = mover.Walk[x-mover.Left]
	b.paths()
	return path
}
