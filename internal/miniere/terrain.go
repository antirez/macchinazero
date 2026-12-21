package miniere

import (
	"math"
	"slices"
)

// A column is a sorted sequence of half-open rock intervals [top, bottom).
// A crater can punch a tunnel through a cliff without taking off its roof.
// Columns are immutable so the bot can try shots on a shallow board copy.
type column []int

type Terrain [Width]column

// Solid reports whether a world pixel is part of the remaining rock.
func (t *Terrain) Solid(x, y int) bool {
	return x >= 0 && x < Width && t[x].solid(y)
}

// Recreate the grass line after reconnecting without keeping a second map
// in Redis or transmitting it every turn.
func OriginalTerrain(seed uint32) *Terrain {
	b := Board{Seed: seed}
	b.landscape()
	return &b.Rock
}

func (c column) solid(y int) bool {
	for len(c) > 0 && c[0] <= y {
		if y < c[1] {
			return true
		}
		c = c[2:]
	}
	return false
}

func (c column) cut(lo, hi int) column {
	out := make(column, 0, len(c)+2)
	for len(c) > 0 {
		a, z := c[0], c[1]
		if a < lo {
			out = append(out, a, min(lo, z))
		}
		if z > hi {
			out = append(out, max(a, hi), z)
		}
		c = c[2:]
	}
	return out
}

// Find the next floor, allowing a small step up but never walking through
// a roof. Height represents a fall through the bottom of the map.
func (c column) floor(y int) int {
	for len(c) > 0 {
		if c[1] > y-8 {
			return c[0]
		}
		c = c[2:]
	}
	return Height
}

// Each formation is one continuous outline. The contour doubles back on
// itself to form chimneys, natural bridges, balconies and deep undercuts.
// Marks hint where to place each miner after the contour is weathered.
type formation struct {
	marks   [Crew]Point
	outline []Point
}

var formations = []formation{
	{ // A forked pinnacle above a narrow gallery.
		[Crew]Point{{161, 60}, {199, 148}, {36, 150}, {89, 126}},
		[]Point{
			{-22, 172}, {4, 168}, {18, 137}, {28, 146}, {43, 151}, {56, 146}, {48, 125},
			{43, 98}, {29, 106}, {23, 93}, {44, 69}, {52, 87}, {63, 76}, {60, 55}, {51, 48},
			{65, 29}, {78, 50}, {73, 86}, {59, 106}, {75, 122}, {94, 130}, {103, 106},
			{90, 101}, {102, 80}, {85, 48}, {98, 35}, {127, 52}, {145, 43}, {151, 24},
			{174, 33}, {146, 52}, {155, 63}, {178, 54}, {193, 82}, {180, 94}, {178, 79},
			{153, 97}, {159, 79}, {130, 85}, {121, 112}, {109, 142}, {122, 157}, {140, 145},
			{147, 124}, {156, 142}, {151, 162}, {167, 175}, {197, 146}, {207, 148},
			{209, 164}, {233, 157}, {213, 177}, {207, 201}, {184, 188}, {196, 220},
			{162, 208}, {159, 255}, {-22, 255},
		},
	},
	{ // Copper bluff, with a shelf over the water and a toothed summit.
		[Crew]Point{{119, 54}, {196, 116}, {32, 116}, {97, 168}},
		[]Point{
			{-18, 130}, {14, 125}, {21, 104}, {36, 119}, {51, 109}, {48, 78}, {30, 71},
			{16, 47}, {43, 49}, {57, 59}, {77, 43}, {92, 50}, {103, 29}, {113, 54},
			{132, 50}, {143, 68}, {170, 68}, {151, 81}, {118, 78}, {92, 98}, {88, 129},
			{73, 118}, {63, 131}, {84, 171}, {105, 167}, {118, 145}, {119, 115}, {139, 98},
			{148, 126}, {166, 132}, {181, 113}, {203, 118}, {219, 96}, {227, 120},
			{211, 142}, {180, 145}, {161, 158}, {152, 181}, {170, 171}, {189, 184},
			{215, 164}, {228, 177}, {199, 198}, {206, 232}, {175, 212}, {156, 250},
			{45, 255}, {47, 209}, {67, 197}, {41, 179}, {22, 186}, {-16, 162},
		},
	},
	{ // Mine shaft flanked by a hook and a split stone spire.
		[Crew]Point{{172, 50}, {208, 161}, {41, 90}, {109, 125}},
		[]Point{
			{-20, 120}, {11, 116}, {12, 84}, {-2, 66}, {20, 61}, {32, 92}, {53, 90},
			{63, 65}, {85, 53}, {85, 73}, {67, 97}, {69, 114}, {48, 120}, {33, 150},
			{57, 163}, {81, 156}, {90, 134}, {111, 119}, {116, 130}, {117, 160},
			{132, 143}, {130, 91}, {108, 98}, {117, 82}, {136, 74}, {143, 41},
			{132, 31}, {154, 27}, {162, 52}, {187, 48}, {202, 66}, {181, 71},
			{164, 65}, {154, 95}, {176, 89}, {186, 100}, {163, 116}, {157, 157},
			{173, 168}, {195, 147}, {209, 162}, {232, 146}, {222, 171}, {200, 188},
			{217, 213}, {192, 207}, {168, 196}, {163, 248}, {-21, 255},
		},
	},
}

func (b *Board) landscape() {
	r := b.random()
	order := r.Perm(len(formations))
	for team := range 2 {
		f := formations[order[team]]
		shape := make([]Point, len(f.outline))
		for i, p := range f.outline {
			shape[i] = Point{p[0] + r.IntN(7) - 3, p[1] + r.IntN(13) - 6}
		}
		// Chaikin subdivision keeps the outline inside the control polygon.
		for range 2 {
			var smooth []Point
			prev := shape[len(shape)-1]
			for _, p := range shape {
				for _, k := range []int{1, 3} {
					smooth = append(smooth, Point{((4-k)*prev[0] + k*p[0]) / 4, ((4-k)*prev[1] + k*p[1]) / 4})
				}
				prev = p
			}
			shape = smooth
		}
		world := func(x int) int {
			if team == 1 {
				return Width - 1 - x
			}
			return x
		}
		phase := r.Float64() * 2 * math.Pi
		for x := 0; x < Width/2; x++ {
			wave := 3*math.Sin(float64(x)/9+phase) + 1.4*math.Sin(float64(x)/3.2+phase)
			b.Rock[world(x)] = sliceAt(shape, x, int(math.Round(wave)))
		}
		for i, p := range f.marks {
			// Look for a flat spot close to the mark with space overhead.
			best := math.MaxInt
			var miner Miner
			for dx := -14; dx <= 14; dx++ {
				x := world(p[0] + dx)
				for s := b.Rock[x]; len(s) > 0; s = s[2:] {
					y := s[0]
					if y < 26 || y > 192 {
						continue
					}
					cost := abs(y-p[1]) + abs(dx)
					for j := -3; j <= 3; j++ {
						cost += abs(b.Rock[x+j].floor(y) - y)
					}
					if cost < best {
						miner = Miner{x, y, 100}
						best = cost
					}
				}
			}
			b.Miners[team*Crew+i] = miner
		}
	}
	// Choose roots on the original skyline, once. A reconnect after a
	// blast must not plant a new cactus on the floor of a fresh crater.
sites:
	for x := 14 + r.IntN(10); x < Width-14; x += 5 + r.IntN(7) {
		y := b.Rock[x].floor(0)
		if y < 22 || y > 202 || abs(b.Rock[x-4].floor(0)-y) > 4 || abs(b.Rock[x+4].floor(0)-y) > 4 {
			continue
		}
		for _, m := range b.Miners {
			if abs(m.X-x) < 33 && abs(m.Y-y) < 38 {
				continue sites
			}
		}
		b.Cacti = append(b.Cacti, Point{x, y})
		x += 30 + r.IntN(17)
	}
}

// Sink a pair of linked charges in each cliff. Pick a seam near a miner,
// leaving enough room that a shot at the miner need not light a fuse.
func (b *Board) plantCharges() {
	r := b.random()
	for side := range 2 {
		best := math.MaxInt
		start := side * Width / 2
		for x := start + 12; x < start+Width/2-32; x += 2 {
			for spans := b.Rock[x]; len(spans) > 0; spans = spans[2:] {
				y := spans[0] + 10
				if y > 190 || !b.roomForCharge(x, y) {
					continue
				}
				for _, slope := range []int{0, -7, 7} {
					u, v := x+20, y+slope
					if !b.roomForCharge(u, v) {
						continue
					}
					dist := math.MaxInt
					for _, m := range b.Miners {
						dist = min(dist, (x-m.X)*(x-m.X)+(y-m.Y)*(y-m.Y),
							(u-m.X)*(u-m.X)+(v-m.Y)*(v-m.Y))
					}
					score := abs(dist-24*24) + r.IntN(320)
					if score < best {
						best = score
						b.Charges[2*side], b.Charges[2*side+1] = Point{x, y}, Point{u, v}
					}
				}
			}
		}
	}
}

func (b *Board) roomForCharge(x, y int) bool {
columns:
	for _, col := range b.Rock[x-5 : x+6] {
		for ; len(col) > 0; col = col[2:] {
			if col[0] <= y-5 && col[1] > y+4 {
				continue columns
			}
		}
		return false
	}
	return true
}

// Intersect a vertical scan line with the closed outline. Half-open edges
// count a shared vertex just once. Adjacent spans coalesce after rounding.
func sliceAt(shape []Point, x, offset int) column {
	var edges []int
	a := shape[len(shape)-1]
	for _, z := range shape {
		if (a[0] <= x) != (z[0] <= x) {
			y := a[1] + (z[1]-a[1])*(x-a[0])/(z[0]-a[0])
			edges = append(edges, clamp(y+offset, 0, Height))
		}
		a = z
	}
	slices.Sort(edges)
	col := column{}
	for len(edges) > 0 {
		top, end := edges[0], edges[1]
		edges = edges[2:]
		if top == end {
			continue
		}
		if len(col) > 0 && col[len(col)-1] == top {
			col[len(col)-1] = end
		} else {
			col = append(col, top, end)
		}
	}
	return col
}

// A walk can follow the tunnel floor even when another miner is directly
// overhead. Send the reachable heights along with the board for aiming.
func (b *Board) paths() {
	m := b.Miners[b.Active]
	var ys [61]int
	ys[30] = m.Y
	for _, dir := range []int{-1, 1} {
		x, y := m.X, m.Y
		for range 30 {
			to := x + dir
			if to < 6 || to >= Width-6 {
				break
			}
			next := b.Rock[to].floor(y)
			// Walking is reversible until the player commits to a move.
			// A drop too steep to climb back needs a jump or rope.
			if next >= b.Lava || abs(y-next) > 3 || b.occupied(to, next) {
				break
			}
			// A step up can put the miner's head through a low overhang
			// even when the approach at the old height was clear.
			if next < y && b.Rock[to].floor(next) != next {
				break
			}
			x, y = to, next
			ys[30+x-m.X] = y
		}
		if dir < 0 {
			b.Left = x
		} else {
			b.Right = x
		}
	}
	b.Walk = ys[30+b.Left-m.X : 31+b.Right-m.X]
}
