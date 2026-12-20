package miniere

import "math"

// Keep fractions of pixels only during a shot. The settled board and the
// replay use integer coordinates, like the terrain collision mask.
type body struct{ dx, dy, vx, vy float64 }

func limit(x, cap float64) float64 { return math.Max(-cap, math.Min(cap, x)) }

func (v *volley) kick(i, damage int, vx, vy float64) {
	m := &v.board.Miners[i]
	m.HP = max(0, m.HP-damage)
	d := &v.bodies[i]
	d.vx = limit(d.vx+vx, 3.8)
	d.vy = limit(d.vy+vy, 3.4)
	v.moving = true
}

func (v *volley) pull(x, y float64) {
	for i, m := range v.board.Miners {
		if m.HP <= 0 {
			continue
		}
		dx, dy := x-float64(m.X), y-6-float64(m.Y)
		dist := math.Hypot(dx, dy)
		if dist >= 60 {
			continue
		}
		f := .22 * (1 - dist/90) / math.Max(8, dist)
		d := &v.bodies[i]
		d.vx *= .93
		d.vy *= .93
		v.kick(i, 0, dx*f, dy*f-.16)
	}
}

func (v *volley) blast(x, y, r, damage int, kick, bias float64) {
	b := v.board
	v.event("blast", x, y, r)
	v.cut(x, y, r)
	for i, m := range b.Miners {
		if m.HP <= 0 {
			continue
		}
		dx, dy := float64(m.X-x), float64(m.Y-4-y)
		dist := math.Hypot(dx, dy)
		if dist >= float64(r+7) {
			continue
		}
		f := math.Min(1, (float64(r+7)-dist)/float64(r+2))
		// A shock wave is strongest at the center. A direct shot also
		// transfers some of its momentum in the direction of fire.
		vx := kick*dx/math.Max(5, dist) + bias
		vy := kick * (.7*dy/math.Max(5, dist) - .63)
		v.kick(i, int(math.Round(float64(damage)*f)), vx*f, vy*f)
	}
}

// Sweep both axes one pixel at a time. Walls and ceilings deflect a miner,
// while a hard landing bleeds off momentum and a gentle one settles.
func (v *volley) integrate() {
	b := v.board
	v.moving = false
	for i, d := range v.bodies {
		m := &b.Miners[i]
		if m.HP <= 0 {
			continue
		}
		d.vy = math.Min(5, d.vy+.15)
		d.dx += d.vx
		d.dy += d.vy
		for math.Abs(d.dx) >= 1 {
			step := int(math.Copysign(1, d.dx))
			x := m.X + step
			if x < 5 || x >= Width-5 || b.Rock[x].floor(m.Y) < m.Y || b.minerAt(i, x, m.Y) != nil {
				d.dx, d.vx = 0, -d.vx*.33
				break
			}
			m.X = x
			d.dx -= float64(step)
		}
		for math.Abs(d.dy) >= 1 {
			step := int(math.Copysign(1, d.dy))
			if step < 0 && (m.Y <= 12 || b.Rock[m.X].solid(m.Y-9) || b.minerAt(i, m.X, m.Y-1) != nil) {
				d.dy, d.vy = 0, -d.vy*.24
				break
			}
			if step > 0 && b.Rock[m.X].solid(m.Y) {
				break
			}
			// A falling miner glances off a helmet rather than stacking
			// directly on top of another miner after a vortex.
			if step > 0 {
				if b.minerAt(i, m.X, m.Y+1) != nil && b.slideOff(i) {
					d.dy, d.vy = 0, .9
					break
				}
			}
			m.Y += step
			d.dy -= float64(step)
			if m.Y >= b.Lava {
				m.HP = 0
				v.event("splash", m.X, b.Lava, 0)
				break
			}
		}
		if m.HP == 0 {
			continue
		}
		if b.Rock[m.X].solid(m.Y) && d.vy >= 0 {
			d.dy = 0
			if d.vy > 2.8 {
				d.vy *= -.23
			} else {
				d.vy = 0
			}
			d.vx *= .66
		} else {
			d.vx *= .985
		}
		if math.Abs(d.vx) < .06 {
			d.vx = 0
		}
		v.bodies[i] = d
		if d.vx != 0 || d.vy != 0 || !b.Rock[m.X].solid(m.Y) {
			v.moving = true
		}
	}
}

// Find the nearest clear edge across all adjacent helmets. Steering away
// from just one helmet can bounce a miner back and forth between two.
// In a narrow shaft with no exit, let the miner fall to the floor.
func (b *Board) slideOff(i int) bool {
	m := &b.Miners[i]
	dir, best := 0, Width
	for _, step := range []int{1, -1} {
		for distance := 1; distance < best; distance++ {
			x := m.X + step*distance
			if x < 5 || x >= Width-5 || b.Rock[x].floor(m.Y) < m.Y || b.minerAt(i, x, m.Y) != nil {
				break
			}
			if b.minerAt(i, x, m.Y+1) == nil {
				dir, best = step, distance
				break
			}
		}
	}
	m.X += dir
	return dir != 0
}
