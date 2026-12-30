// Package miniere owns the simulation. The browser animates movement and
// flight paths. It never decides a landing, a hit or damage.
package miniere

import (
	"math"
	"math/rand/v2"
	"slices"
)

const (
	Crew        = 4
	Width       = 480
	Height      = 240
	AirTurn     = 6       // Two turns per round. Both crews unlock strikes in round four.
	SuddenDeath = 10 * 60 // Seconds of turn time shared by both crews.
	lavaStep    = 5       // 20 display pixels at 1920 x 1080.
)

const (
	Rocket = iota
	Banana
	Scatter
	Drill
	Grenade
	Vortex
	Rail
	Meteors
	Weapons
	// Utility slots follow the projectile inventory. Keep the rope at 8.
	Teleport
)

type Miner struct {
	X, Y, HP int // Feet, in world pixels.
}

type Board struct {
	Seed                     uint32
	Rock                     Terrain
	Cacti                    []Point  // Original roots, for scenery only.
	Charges                  [4]Point // Buried dynamite. A zero point is a spent charge.
	Walk                     []int
	Miners                   [2 * Crew]Miner // Gold, then blue.
	Ammo                     [2][Weapons]int
	Teleported               [2]bool // One trip per crew. Older rooms start with both available.
	Next                     [2]int  // Next miner in each crew’s rotation.
	Turn, Active, Wind, Lava int
	Played                   int64 // Completed turns only, capped at SuddenDeath.
	Left, Right              int   // Inclusive walking range of the active miner.
	Jumped                   bool
	Winner                   int // -1 for a draw or an unfinished game.
	Reason                   string
}

type Move struct {
	X, Angle, Power, Weapon, Target int
	TargetY                         int `json:",omitempty"` // Teleport destination at the miner's feet.
	Approach                        int `json:",omitempty"` // Meteor travel direction, -1 or +1.
	Jump                            int // -1 or +1 for a jump instead of firing.
	Fuse                            int // Grenade seconds. Zero selects the two-second default.
}

// Frames are 1/60 s. Branches of a cluster bomb share a timeline, so no
// client physics or floating-point agreement is needed for the replay.
type Point [2]int
type Flight struct {
	At   int
	Path []Point
}

type Impact struct {
	At, X, Y, R int
	Effect      string // blast, bore, bounce, pull, spark, fuse or splash
}

// Damage is shown after all projectiles and falling miners have settled.
// Count HP down over [At, Stop], then leave room for a knockout animation.
type Damage struct {
	Miner, At, Stop int
}
type Shot struct {
	Move
	Route            []Point // Walk, optional jump, then walk to the firing position.
	Takeoff, Landing int     // Airborne frames [Takeoff, Landing).
	Rope             *Rope   `json:",omitempty"`
	Exit             []Point `json:",omitempty"`
	Shooter          int
	Flights          []Flight
	Impacts          []Impact
	Tracks           [2 * Crew][][4]int // Changes only: frame, feet X, feet Y, HP.
	Frames           int
	Tally            []Damage
	End              int // First frame after the entire replay, including the tally.
}

func (b *Board) random() *rand.Rand {
	return rand.New(rand.NewPCG(uint64(b.Seed), uint64(b.Turn)))
}

func New(seed uint32, practice bool) Board {
	b := Board{Seed: seed, Lava: 216, Winner: -1}
	b.landscape()
	b.plantCharges()
	// Split each crew across the gorge. Both get a summit, a sheltered
	// position and two outposts, with a choice of short and long shots.
	for _, slot := range []int{1, 2} {
		a, z := slot, Crew+slot
		b.Miners[a], b.Miners[z] = b.Miners[z], b.Miners[a]
	}
	for i := range b.Ammo {
		b.Ammo[i] = [Weapons]int{-1, 2, 3, 1, 3, 1, 2, 1}
	}
	if !practice {
		b.Active = b.random().IntN(2) * Crew
	}
	b.begin()
	return b
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
func clamp(x, lo, hi int) int { return min(hi, max(lo, x)) }
func (b *Board) Side() int    { return b.Active / Crew }
func (b *Board) begin() {
	b.Jumped = false
	if b.Turn%2 == 0 {
		b.Wind = b.random().IntN(17) - 8
	}
	b.paths()
}

func (b *Board) Available(w int) bool {
	if w == Teleport {
		return !b.Teleported[b.Side()]
	}
	return w >= Rocket && w < Weapons && b.Ammo[b.Side()][w] != 0 &&
		(b.Turn >= AirTurn || w != Drill && w != Meteors)
}

func (b *Board) Legal(m Move) bool {
	if b.Reason != "" || m.X < b.Left || m.X > b.Right {
		return false
	}
	if m.Fuse != 0 && (m.Weapon != Grenade || m.Fuse < 1 || m.Fuse > 3) {
		return false
	}
	if m.Jump != 0 {
		return !b.Jumped && (m.Jump == -1 || m.Jump == 1) && b.jump(m.X, m.Jump, nil) != (Point{})
	}
	if m.Weapon == Meteors {
		if m.Approach != -1 && m.Approach != 1 {
			return false
		}
	} else if m.Approach != 0 {
		return false
	}
	if m.Weapon == Teleport {
		same := m.Target == m.X && m.TargetY == b.Walk[m.X-b.Left]
		if same || !b.CanTeleport(m.Target, m.TargetY) {
			return false
		}
	}
	return b.Available(m.Weapon) &&
		m.Angle >= -90 && m.Angle <= 270 && m.Power >= 10 && m.Power <= 100 &&
		m.Target >= 0 && m.Target < Width
}

func (b *Board) Play(m Move) Shot {
	s := Shot{Move: m, Route: b.walkTo(m.X)}
	miner := &b.Miners[b.Active]
	if m.Jump != 0 {
		s.Takeoff = len(s.Route)
		landing := b.jump(m.X, m.Jump, &s.Route)
		s.Landing = len(s.Route)
		miner.X, miner.Y = landing[0], landing[1]
		b.Jumped = true
		b.paths()
		return s
	}
	if m.Weapon == Teleport {
		before := b.Miners
		b.Teleported[b.Side()] = true
		miner.X, miner.Y = m.Target, m.TargetY
		// Move between the two pulses. No projectile travels through the rock.
		s.Frames = 48
		s.Flights = []Flight{}
		s.Tracks[b.Active] = [][4]int{{s.Frames / 2, miner.X, miner.Y, miner.HP}}
		b.next()
		s.tally(before, b.Miners)
		return s
	}
	return b.shoot(m, s.Route, true)
}

func (b *Board) shoot(m Move, route []Point, replay bool) Shot {
	s := Shot{Move: m, Route: route}
	before := b.Miners
	b.Miners[b.Active].X, b.Miners[b.Active].Y = m.X, b.Walk[m.X-b.Left]
	if m.Weapon != Rocket {
		b.Ammo[b.Side()][m.Weapon]--
	}
	sim := volley{board: b, shot: &s, replay: replay}
	sim.run()
	b.next()
	if replay {
		s.tally(before, b.Miners)
	}
	return s
}

func (s *Shot) tally(before, after [2 * Crew]Miner) {
	// Sweep across the mine once, including losses to rising lava and
	// aggregating multiple hits on the same miner into one countdown.
	s.End = s.Frames + 48
	for i, m := range after {
		if m.HP < before[i].HP {
			s.Tally = append(s.Tally, Damage{Miner: i})
		}
	}
	slices.SortStableFunc(s.Tally, func(a, b Damage) int {
		return after[a.Miner].X - after[b.Miner].X
	})
	for j := range s.Tally {
		d := &s.Tally[j]
		i := d.Miner
		d.At = s.End
		d.Stop = d.At + 18 + (before[i].HP-after[i].HP)/5
		s.End = d.Stop + 10
		if after[i].HP == 0 {
			s.End += 28
		}
	}
}

func (b *Board) carve(x, y, r int) {
	for i := max(0, x-r); i <= min(Width-1, x+r); i++ {
		dy := int(math.Sqrt(float64(r*r - (i-x)*(i-x))))
		b.Rock[i] = b.Rock[i].cut(y-dy, y+dy+1)
	}
}

func (b *Board) finished(reason string) bool {
	var hp [2]int
	for i, m := range b.Miners {
		hp[i/Crew] += m.HP
	}
	if hp[0] == 0 || hp[1] == 0 {
		b.Reason = reason
		b.Winner = -1
		if hp[0] > 0 {
			b.Winner = 0
		}
		if hp[1] > 0 {
			b.Winner = 1
		}
		return true
	}
	return false
}

func (b *Board) next() {
	b.Next[b.Side()] = (b.Active + 1) % Crew
	side := 1 - b.Side()
	b.Turn++
	// Resolve the shot first. Flooding must never undo a decisive hit.
	if b.finished("Knockout") {
		return
	}
	if b.Played >= SuddenDeath {
		b.Lava = max(0, b.Lava-lavaStep)
		for i, m := range b.Miners {
			if m.Y >= b.Lava {
				b.Miners[i].HP = 0
			}
		}
		if b.finished("Lava") {
			return
		}
	}
	for j := range Crew {
		b.Active = side*Crew + (b.Next[side]+j)%Crew
		if b.Miners[b.Active].HP > 0 {
			break
		}
	}
	b.begin()
}
func (b *Board) Skip() { b.next() }

// The cave bot uses the same shot simulator and ammo rules. A small aiming
// error keeps its shots fallible, and it won't spend a limited weapon on air.
func (b Board) CPU() Move {
	// Spend the turn escaping a flood only when this miner would drown.
	if b.Played >= SuddenDeath && b.Miners[b.Active].Y >= b.Lava-lavaStep && b.Available(Teleport) {
		best := b.Lava - lavaStep
		var escape Move
		for x, col := range b.Rock {
			if len(col) > 0 && col[0] < best && b.CanTeleport(x, col[0]) {
				best = col[0]
				escape = Move{X: b.Miners[b.Active].X, Weapon: Teleport, Target: x, TargetY: best, Power: 100}
			}
		}
		if escape.Weapon == Teleport {
			return escape
		}
	}
	choice, best := b.bestShot(80)
	if !b.Jumped {
		// Try the current spot and both ends of the walk. Each trial
		// uses the same initial shot samples as the turn after landing.
		m := b.Miners[b.Active]
		for _, x := range []int{m.X, b.Left, b.Right} {
			for _, dir := range []int{-1, 1} {
				jump := Move{X: x, Jump: dir}
				if !b.Legal(jump) {
					continue
				}
				trial := b
				trial.Play(jump)
				_, score := trial.bestShot(24)
				// Favor climbing out of holes, especially near the lava.
				score += clamp((m.Y-trial.Miners[b.Active].Y)/3, -10, 10) - 6
				if score > best {
					best, choice = score, jump
				}
			}
		}
	}
	return choice
}

func (b *Board) bestShot(samples int) (Move, int) {
	r := b.random()
	// Give the player time to move between air strikes. Vary the first
	// opportunity by mine, and keep the same window after a jump.
	airSupport := b.Turn/2%3 == int(b.Seed%3)
	best := -10000
	choice := Move{X: b.Miners[b.Active].X, Angle: 135, Power: 64}
	for i := 0; i < samples; i++ {
		x := b.Left + r.IntN(b.Right-b.Left+1)
		m := Move{X: x, Angle: 5 + r.IntN(76), Power: 26 + r.IntN(75)}
		// A ridge may lie between opponents on the same side of the
		// gorge. Try both high arcs and direct shots at live targets.
		target := b.Miners[r.IntN(Crew)]
		if target.HP == 0 {
			continue
		}
		if target.X < x {
			m.Angle = 180 - m.Angle
		}
		// Mix indirect fire with bank shots, crowd control and a few
		// direct shots. Keep heavy ordnance for a worthwhile hit.
		w := [...]int{Scatter, Rocket, Rocket, Banana, Rocket, Grenade, Rail, Vortex, Rocket, Meteors, Rocket, Drill}[i%12]
		if b.Available(w) && (airSupport || w != Drill && w != Meteors) {
			m.Weapon = w
		}
		if m.Weapon == Grenade {
			m.Fuse = 1 + r.IntN(3)
		}
		if m.Weapon == Drill || m.Weapon == Meteors {
			m.Target = clamp(target.X+r.IntN(13)-6, 0, Width-1)
			if m.Weapon == Meteors {
				m.Approach = 2*r.IntN(2) - 1
			}
		}
		if m.Weapon == Scatter || m.Weapon == Rail {
			dx, dy := target.X-x, b.Walk[x-b.Left]-target.Y
			m.Angle = int(math.Round(math.Atan2(float64(dy), float64(dx)) * 180 / math.Pi))
			if m.Angle < -90 {
				m.Angle += 360
			}
		}
		trial := *b
		trial.shoot(m, nil, false)
		// Prefer a new firing position if the shots are otherwise close.
		score := r.IntN(8) + min(7, abs(x-b.Miners[b.Active].X)/2)
		for j, before := range b.Miners {
			diff := before.HP - trial.Miners[j].HP
			if j < Crew {
				score += diff
			} else {
				score -= diff * 2
			}
		}
		if m.Weapon != Rocket {
			score -= 10
			if b.Ammo[1][m.Weapon] == 1 {
				score -= 15
			}
		}
		if score > best {
			best, choice = score, m
		}
	}
	choice.Angle = clamp(choice.Angle+r.IntN(6)-r.IntN(6), -90, 270)
	choice.Power = clamp(choice.Power+r.IntN(9)-r.IntN(9), 10, 100)
	return choice, best
}
