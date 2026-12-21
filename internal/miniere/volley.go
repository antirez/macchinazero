package miniere

import "math"

// All rounds in a volley advance together. A fragment sees the hole and
// the moving targets left by earlier impacts, never a future crater.
type volley struct {
	board        *Board
	shot         *Shot
	replay       bool // The bot runs the same physics without recording paths.
	frame, count int
	rounds       [6]round
	detonate     [4]int // Absolute frames, zero while unlit.
	bodies       [2 * Crew]body
	moving       bool
}

type round struct {
	x, y, vx, vy   float64
	at, fuse, cuts int
	stuck, done    bool
	hit            [2 * Crew]bool
}

func (v *volley) add(p round) {
	v.rounds[v.count] = p
	v.count++
	if v.replay {
		v.shot.Flights = append(v.shot.Flights, Flight{At: p.at})
	}
}

func (v *volley) event(effect string, x, y, r int) {
	if v.replay {
		v.shot.Impacts = append(v.shot.Impacts, Impact{v.frame, x, y, r, effect})
	}
}

// All destructive tools, including drilling and rail shots, go through
// the same terrain mask. A charge burns just once, even in a cluster hit.
func (v *volley) cut(x, y, r int) {
	v.board.carve(x, y, r)
	v.moving = true
	for i, p := range v.board.Charges {
		if p == (Point{}) || p[1] >= v.board.Lava || v.detonate[i] != 0 {
			continue
		}
		dx, dy := p[0]-x, p[1]-y
		if dx*dx+dy*dy <= (r+4)*(r+4) {
			v.detonate[i] = v.frame + 18
			v.event("fuse", p[0], p[1], 0)
		}
	}
}

func (v *volley) run() {
	s, b := v.shot, v.board
	a := float64(s.Angle) * math.Pi / 180
	speed := float64(s.Power)*.047 + .65
	x, y := float64(s.X), float64(b.Miners[b.Active].Y-4)
	launch := func(angle, speed float64) round {
		return round{x: x, y: y, vx: math.Cos(angle) * speed, vy: -math.Sin(angle) * speed}
	}
	switch s.Weapon {
	case Scatter:
		for i := -2; i <= 2; i++ {
			v.add(launch(a+float64(i)*.055, 9))
		}
	case Drill:
		v.add(round{x: float64(s.Target), y: -28, vy: 4})
	case Meteors:
		// In calm air the centre meteor crosses the marked surface.
		// The volley stays parallel. Wind and intervening ridges can
		// change the actual impacts, including on the two outer lanes.
		y := b.Rock[s.Target].floor(0)
		slope := .4 * float64(s.Approach)
		for i, offset := range []int{0, -29, 29} {
			x := float64(s.Target+offset) - slope*float64(min(y, b.Lava)+18)
			v.add(round{x: x, y: -18, vx: slope * 3.4, vy: 3.4, at: i * 17})
		}
	case Rail:
		v.add(launch(a, 15))
	default:
		p := launch(a, speed)
		if s.Weapon == Grenade {
			if s.Fuse == 0 {
				s.Fuse = 2
			}
			p.fuse = s.Fuse * 60
		}
		v.add(p)
	}
	for v.frame = 0; v.frame < 360; v.frame++ {
		before := b.Miners
		live := false
		for i := 0; i < v.count; i++ {
			p := &v.rounds[i]
			if p.done {
				continue
			}
			if v.frame >= p.at {
				if v.frame > p.at {
					p.done = v.step(p)
				}
				if v.replay {
					f := &s.Flights[i]
					f.Path = append(f.Path, Point{int(math.Round(p.x)), int(math.Round(p.y))})
				}
				s.Frames = v.frame + 1
			}
			live = live || !p.done
		}
		for i, at := range v.detonate {
			if at == 0 {
				continue
			}
			if at > v.frame {
				live = true
				continue
			}
			p := b.Charges[i]
			b.Charges[i] = Point{}
			v.detonate[i] = 0
			v.blast(p[0], p[1], 22, 68, 2.4, 0)
			s.Frames = v.frame + 1
			live = true // This blast may have lit a charge earlier in the array.
		}
		if v.moving {
			v.integrate()
		}
		if v.replay {
			for i, m := range b.Miners {
				if m != before[i] {
					s.Tracks[i] = append(s.Tracks[i], [4]int{v.frame, m.X, m.Y, m.HP})
				}
			}
		}
		if !live && !v.moving {
			break
		}
	}
	// Leave time for an exceptionally long fall before ending the replay.
	s.Frames = max(s.Frames, v.frame-18)
}

func (v *volley) step(p *round) bool {
	b, w := v.board, v.shot.Weapon
	age := v.frame - p.at
	fragment := w == Banana && p.at != 0
	if p.fuse > 0 && v.frame >= p.fuse {
		x, y := int(math.Round(p.x)), int(math.Round(p.y))
		if y >= 0 {
			switch w {
			case Grenade:
				v.blast(x, y, 21, 72, 2.1, 0)
			case Vortex:
				v.blast(x, y, 14, 55, .65, 0)
			case Banana:
				v.blast(x, y, 10, 26, .92, 0)
			}
		}
		return true
	}
	if p.stuck {
		if w == Vortex {
			v.pull(p.x, p.y)
		}
		return false
	}
	if age > 230 || w == Scatter && age > 32 || w == Rail && age > 18 {
		return true
	}
	steps := max(1, int(math.Ceil(math.Max(math.Abs(p.vx), math.Abs(p.vy)))))
	for range steps {
		nx, ny := p.x+p.vx/float64(steps), p.y+p.vy/float64(steps)
		x, y := int(math.Round(nx)), int(math.Round(ny))
		if x < 0 || x >= Width {
			// A diagonal strike can enter over the side of the map.
			if w == Meteors && y < b.Lava && (x < 0 && p.vx > 0 || x >= Width && p.vx < 0) {
				p.x, p.y = nx, ny
				continue
			}
			return true
		}
		if y >= b.Lava {
			v.event("splash", x, b.Lava, 0)
			return true
		}
		if y < 0 {
			p.x, p.y = nx, ny
			continue
		}
		rock := b.Rock[x].solid(y)
		if w == Drill {
			if rock && p.cuts == 0 {
				p.cuts = y + 18
				p.vy = .85
			}
			if p.cuts > 0 {
				p.x, p.y = nx, ny
				if y >= p.cuts {
					v.blast(x, y, 20, 55, 1.9, 0)
					return true
				}
				if (p.cuts-y)%3 == 0 && (rock || b.Rock[x].solid(y+3)) {
					v.event("bore", x, y, 4)
					v.cut(x, y, 4)
				}
				return false
			}
			p.x, p.y = nx, ny
			continue
		}
		target := false
		for j, m := range b.Miners {
			if m.HP <= 0 || (j == b.Active && !fragment && (age <= 5 || w == Rail)) || abs(x-m.X) > 3 || abs(y-m.Y+4) > 4 {
				continue
			}
			if w == Rail {
				if !p.hit[j] {
					p.hit[j] = true
					v.event("spark", x, y, 0)
					v.kick(j, 49, p.vx*.12, p.vy*.08-.72)
				}
			} else {
				target = true
				break
			}
		}
		if w == Rail {
			p.x, p.y = nx, ny
			if rock {
				v.event("bore", x, y, 3)
				v.cut(x, y, 3)
				p.cuts++
				if p.cuts == 11 {
					return true
				}
			}
			continue
		}
		if !rock && !target {
			p.x, p.y = nx, ny
			continue
		}
		if (w == Grenade || fragment) && rock && !target {
			if fragment && p.fuse == 0 {
				p.fuse = v.frame + 10
			}
			// Reverse only the velocity normal to the surface. The other
			// component loses energy to friction, allowing bank shots.
			wall := b.Rock[x].solid(int(math.Round(p.y)))
			if math.Hypot(p.vx, p.vy) > .7 {
				v.event("bounce", x, y, 0)
			}
			if wall {
				p.vx *= -.59
				p.vy *= .81
			} else {
				p.vx *= .78
				p.vy *= -.53
			}
			if math.Hypot(p.vx, p.vy) < .28 {
				p.stuck = true
			}
			return false
		}
		p.x, p.y = nx, ny
		switch w {
		case Rocket:
			v.blast(x, y, 18, 68, 2.25, p.vx*.11)
		case Banana:
			if fragment {
				v.blast(x, y, 10, 26, .92, 0)
				break
			}
			v.blast(x, y, 12, 30, 1, 0)
			for i := -2; i <= 2; i++ {
				v.add(round{x: nx, y: ny - 3, vx: float64(i) * .79, vy: -1.95 + .32*float64(abs(i)), at: v.frame + 1})
			}
		case Scatter:
			v.blast(x, y, 5, max(5, 21-age), .31, p.vx*.047)
		case Grenade:
			v.blast(x, y, 21, 72, 2.1, 0)
		case Vortex:
			v.event("pull", x, y, 0)
			p.stuck = true
			p.fuse = v.frame + 36
			return false
		case Meteors:
			v.blast(x, y, 15, 44, 1.7, 0)
		}
		return true
	}
	switch w {
	case Scatter:
		p.vy += .014
	case Rail, Drill:
	case Meteors:
		p.vx += .045*.4*float64(v.shot.Approach) + float64(b.Wind)*.0019
		p.vy += .045
	default:
		p.vx += float64(b.Wind) * .0019
		p.vy += .058
	}
	return false
}
