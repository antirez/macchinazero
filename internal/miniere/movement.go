package miniere

import "math"

// A local walk is a preview until the miner jumps or fires. Reconstruct the
// route for the other player from the same floor heights that bound the walk.
func (b *Board) walkTo(to int) []Point {
	m := b.Miners[b.Active]
	var route []Point
	for x, y := m.X, m.Y; x != to; {
		x += clamp(to-x, -1, 1)
		floor := b.Walk[x-b.Left]
		for y+4 < floor {
			y += 4
			route = append(route, Point{x, y})
		}
		y = floor
		route = append(route, Point{x, y}, Point{x, y})
	}
	return route
}

func (b *Board) occupied(x, y int) bool {
	return b.minerAt(b.Active, x, y) != nil
}

// CanTeleport checks an exact ledge, including cave floors below other
// ledges. The client picks a floor, never a point inside a rock interval.
func (b *Board) CanTeleport(x, y int) bool {
	if x < 6 || x >= Width-6 || y < 9 || y >= b.Lava || b.Rock[x].floor(y) != y || b.occupied(x, y) {
		return false
	}
	if b.Played >= SuddenDeath && y >= b.Lava-lavaStep {
		return false
	}
	for i := x - 2; i <= x+2; i++ {
		if b.Rock[i].floor(y) < y-2 {
			return false
		}
	}
	m := b.Miners[b.Active]
	return x != m.X || y != m.Y
}

func (b *Board) minerAt(except, x, y int) *Miner {
	for i, m := range b.Miners {
		if i != except && m.HP > 0 && abs(x-m.X) < 7 && abs(y-m.Y) < 8 {
			return &b.Miners[i]
		}
	}
	return nil
}

// Sweep one pixel at a time, including on the way up through thin ceilings.
// A miner can slide up a crater wall until clear of the lip. A blocked jump
// or a landing in lava is unavailable and costs nothing.
func (b *Board) jump(from, dir int, route *[]Point) Point {
	x, y := from, b.Walk[from-b.Left]
	alt, vy := float64(y), -3.4
	for tick := 0; tick < 96; tick++ {
		alt += vy
		vy += .16
		dest := int(math.Round(alt))
		for y != dest {
			step := clamp(dest-y, -1, 1)
			if step > 0 && b.Rock[x].solid(y) {
				if x == from && y == b.Walk[from-b.Left] {
					return Point{}
				}
				if route != nil {
					*route = append(*route, Point{x, y})
				}
				return Point{x, y}
			}
			if step < 0 && (y <= 12 || b.Rock[x].solid(y-9)) || b.occupied(x, y+step) {
				alt, vy = float64(y), 0
				break
			}
			y += step
			if y >= b.Lava {
				return Point{}
			}
		}
		next := x + dir
		if next >= 6 && next < Width-6 && b.Rock[next].floor(y) >= y && !b.occupied(next, y) {
			x = next
		}
		if route != nil {
			*route = append(*route, Point{x, y})
		}
	}
	return Point{}
}

// Supply both possible landings at every takeoff point so the controls can
// update immediately during a walk. These hints never go into Redis.
func (b *Board) Landings() [][2]Point {
	if b.Jumped || b.Reason != "" {
		return nil
	}
	out := make([][2]Point, len(b.Walk))
	for i := range out {
		out[i] = [2]Point{b.jump(b.Left+i, -1, nil), b.jump(b.Left+i, 1, nil)}
	}
	return out
}
