package miniere

import (
	"math/rand/v2"
	"slices"
	"testing"
)

func TestCaves(t *testing.T) {
	// Run entire matches, including misses, sideways shots, craters, the
	// rising lava and some very awkward starting angles at the map edges.
	r := rand.New(rand.NewPCG(12, 82))
	for seed := range 160 {
		b := New(uint32(seed), false)
		for _, m := range b.Miners {
			if m.HP != 100 || !b.Rock[m.X].solid(m.Y) || b.Rock[m.X].floor(m.Y) != m.Y {
				t.Fatalf("bad spawn at seed %d: %+v", seed, m)
			}
		}
		for b.Reason == "" {
			b.Played = min(SuddenDeath, int64(b.Turn+1)*20)
			if b.Turn >= 74 || b.Miners[b.Active].HP <= 0 {
				t.Fatalf("invalid active turn %d", b.Turn)
			}
			for j := 1; j < len(b.Walk); j++ {
				if abs(b.Walk[j]-b.Walk[j-1]) > 3 {
					t.Fatalf("walk crosses a cliff at seed %d, turn %d, x=%d: %d to %d", seed, b.Turn, b.Left+j, b.Walk[j-1], b.Walk[j])
				}
			}
			i := b.Active
			if seed%2 == 1 {
				jump := Move{X: b.Left + r.IntN(b.Right-b.Left+1), Jump: 2*r.IntN(2) - 1}
				if b.Legal(jump) {
					s := b.Play(jump)
					for _, p := range s.Route[s.Takeoff:] {
						if b.Rock[p[0]].floor(p[1]) < p[1] || p[1] >= b.Lava || b.occupied(p[0], p[1]) {
							t.Fatalf("jump collided at seed %d, turn %d, point %v", seed, b.Turn, p)
						}
					}
					m := b.Miners[i]
					if !b.Rock[m.X].solid(m.Y) || b.Active != i {
						t.Fatalf("invalid landing at seed %d", seed)
					}
				}
			}
			m := Move{X: b.Left + r.IntN(b.Right-b.Left+1), Angle: r.IntN(361) - 90, Power: r.IntN(91) + 10, Weapon: r.IntN(Weapons), Target: r.IntN(Width)}
			if !b.Available(m.Weapon) {
				m.Weapon = Rocket
			}
			if m.Weapon == Meteors {
				m.Approach = 2*r.IntN(2) - 1
			}
			if !b.Legal(m) {
				t.Fatalf("invalid walk at seed %d", seed)
			}
			prev := b
			before := b.Miners
			s := b.Play(m)
			at, x := s.Frames+48, -1
			var seen [2 * Crew]bool
			for _, d := range s.Tally {
				end := b.Miners[d.Miner]
				if d.At != at || d.Stop <= at || end.X < x || seen[d.Miner] {
					t.Fatalf("out-of-order damage at seed %d: %+v", seed, s.Tally)
				}
				seen[d.Miner] = true
				x, at = end.X, d.Stop+10
				if end.HP == 0 {
					at += 28
				}
			}
			for j, m := range b.Miners {
				if seen[j] != (before[j].HP > m.HP) {
					t.Fatalf("wrong damage list at seed %d: %+v", seed, s.Tally)
				}
			}
			if s.End != at {
				t.Fatalf("replay length %d, want %d", s.End, at)
			}
			if s.Frames > 460 || len(s.Flights) < 1 || len(s.Flights) > 6 {
				t.Fatal("unbounded replay")
			}
			for _, f := range s.Flights {
				if f.Path == nil || len(f.Path)+f.At > s.Frames {
					t.Fatal("invalid replay path")
				}
			}
			for i, miner := range b.Miners {
				if miner.HP > 0 && (!b.Rock[miner.X].solid(miner.Y) || miner.Y >= b.Lava) {
					t.Fatalf("unsettled miner at seed %d, turn %d: %+v", seed, b.Turn, miner)
				}
				for _, p := range s.Tracks[i] {
					if p[0] >= s.Frames+48 || p[1] < 0 || p[1] >= Width || p[2] < 0 || p[2] > Height {
						t.Fatalf("invalid replay point %v", p)
					}
				}
			}
			for x, y := range b.Rock {
				if slices.Equal(y, prev.Rock[x]) {
					continue
				}
				for h := range Height {
					if y.solid(h) && !prev.Rock[x].solid(h) {
						t.Fatal("a crater filled itself in")
					}
				}
			}
			if b.Reason == "" && (b.Side() == prev.Side() || b.Turn%2 == 1 && prev.Wind != b.Wind) {
				t.Fatal("unfair turn")
			}
		}
	}
}

func TestWeaponEffects(t *testing.T) {
	for weapon, flights := range []int{1, 6, 5, 1, 1, 1, 1, 3} {
		b := New(7, true)
		for x := range b.Rock {
			b.Rock[x] = column{140, Height}
		}
		for i := range b.Miners {
			b.Miners[i].Y = 140
			b.Miners[i].X = 40 + i*44
		}
		b.Turn = AirTurn
		b.paths()
		m := Move{X: b.Miners[0].X, Power: 75, Weapon: weapon, Target: b.Miners[1].X}
		if weapon == Meteors {
			m.Approach = 1
			b.Wind = 0
		}
		if !b.Legal(m) {
			t.Fatal("legal shot rejected")
		}
		shot := b.Play(m)
		if len(shot.Flights) != flights || b.Miners[1].HP == 100 {
			t.Fatalf("weapon %d: %d trajectories, hit points %d", weapon, len(shot.Flights), b.Miners[1].HP)
		}
		if weapon == Drill && b.Rock[m.Target][0] <= 160 {
			t.Fatal("drill did not dig through rock")
		}
	}
}

func TestTeleport(t *testing.T) {
	b := firingRange()
	// A covered ledge beneath a solid shelf.
	for i := 170; i <= 192; i++ {
		b.Rock[i] = column{42, 70, 90, Height}
	}
	b.Rock[190] = column{42, 84, 90, Height}
	m := Move{Weapon: Teleport, Power: 100, X: 62, Target: 180, TargetY: 90}
	for _, p := range []Point{{-1, 140}, {Width, 140}, {180, -1}, {180, Height}, {180, 89}, {180, 91}, {190, 90}, {106, 140}, {60, 140}, {62, 140}} {
		bad := m
		bad.Target, bad.TargetY = p[0], p[1]
		if b.Legal(bad) {
			t.Fatalf("unsafe or empty teleport to %v", p)
		}
	}
	if !b.Legal(m) || !b.CanTeleport(180, 42) {
		t.Fatal("expected both floors to be reachable")
	}
	before := b
	s := b.Play(m)
	if b.Miners[0] != (Miner{180, 90, 100}) || b.Turn != 1 || b.Side() != 1 || b.Ammo != before.Ammo ||
		!b.Teleported[0] || !b.Available(Teleport) || len(s.Impacts) != 0 || len(s.Tracks[0]) != 1 || s.End <= s.Frames {
		t.Fatal("teleport did not move one miner and end the turn")
	}
	b.Skip()
	if b.Available(Teleport) {
		t.Fatal("a second miner in the crew got another teleport")
	}
}

func TestTeleportFlood(t *testing.T) {
	b := firingRange()
	b.Skip()
	b.Lava = 144
	b.Played = SuddenDeath
	for i := 230; i <= 250; i++ {
		b.Rock[i] = column{90, Height}
	}
	if b.CanTeleport(150, 140) {
		t.Fatal("should reject the next lava line")
	}
	move := b.CPU()
	if move.Weapon != Teleport || !b.Legal(move) {
		t.Fatalf("expected a safe escape, got %+v", move)
	}
	s := b.Play(move)
	if b.Lava != 139 || b.Miners[Crew].HP != 100 || b.Miners[0].HP != 0 || len(s.Tally) != 1 || b.Reason != "Lava" {
		t.Fatal("teleport bypassed the normal end-of-turn flood")
	}
}

func TestInvalidShots(t *testing.T) {
	b := New(3, true)
	m := Move{X: b.Miners[0].X, Power: 85}
	for _, mutate := range []func(*Move){
		func(m *Move) { m.X = b.Left - 1 }, func(m *Move) { m.X = b.Right + 1 },
		func(m *Move) { m.Weapon = Weapons }, func(m *Move) { m.Weapon = -1 },
		func(m *Move) { m.Power = 101 }, func(m *Move) { m.Angle = -91 },
		func(m *Move) { m.Target = Width },
	} {
		bad := m
		mutate(&bad)
		if b.Legal(bad) {
			t.Errorf("accepted illegal shot %+v", bad)
		}
	}
	b.Ammo[0][Drill] = 0
	m.Weapon = Drill
	if b.Legal(m) {
		t.Fatal("unlimited drills")
	}
}

func TestBot(t *testing.T) {
	var shots, moved, jumped int
	for seed := range 24 {
		b := New(uint32(seed), true)
		lastDrop := -6
		for b.Reason == "" {
			b.Played = min(SuddenDeath, int64(b.Turn+1)*20)
			if b.Side() == 0 {
				b.Skip()
				continue
			}
			start := b.Miners[b.Active].X
			for {
				m := b.CPU()
				if !b.Legal(m) {
					t.Fatalf("bot chose illegal move %+v", m)
				}
				b.Play(m)
				if m.Jump != 0 {
					jumped++
					continue
				}
				shots++
				if m.Weapon == Drill || m.Weapon == Meteors {
					if b.Turn-lastDrop < 6 {
						t.Fatalf("consecutive CPU air strikes at seed %d", seed)
					}
					lastDrop = b.Turn
				}
				if abs(m.X-start) >= 5 {
					moved++
				}
				break
			}
		}
		if b.Turn > 74 {
			t.Fatal("game did not finish")
		}
	}
	t.Logf("%d CPU shots, %d changed position by at least 5 pixels, %d jumps", shots, moved, jumped)
	if moved*2 < shots || jumped == 0 {
		t.Fatal("CPU rarely relocates")
	}
}

func TestWalkStopsAtLedges(t *testing.T) {
	for _, dir := range []int{-1, 1} {
		b := Board{Lava: 216}
		b.Miners[0] = Miner{200, 80, 100}
		b.Ammo[0][Rocket] = -1
		for x := range Width {
			b.Rock[x] = column{150, Height}
		}
		b.Rock[200] = column{80, Height}
		b.Rock[200+dir] = column{83, Height}
		b.paths()
		if !b.Legal(Move{X: 200 + dir, Power: 50}) {
			t.Fatal("a three-pixel step should be walkable")
		}
		beyond := 200 + 2*dir
		if b.Legal(Move{X: beyond, Power: 50}) || b.Legal(Move{X: beyond, Jump: dir}) || b.Retreat(0, beyond) != nil {
			t.Fatal("walking or retreating should stop at the edge")
		}
		jump := Move{X: 200 + dir, Jump: dir}
		if !b.Legal(jump) {
			t.Fatal("should still be able to jump off the ledge")
		}
		b.Play(jump)
		if b.Miners[0].Y != 150 {
			t.Fatal("jump did not land on the lower floor")
		}
	}
}

func TestLowStep(t *testing.T) {
	b := Board{Lava: 216}
	b.Miners[0] = Miner{205, 177, 100}
	b.Rock[205] = column{177, Height}
	// Seven pixels of headroom on the left, exactly eight on the right.
	b.Rock[204] = column{168, 169, 176, Height}
	b.Rock[206] = column{167, 168, 176, Height}
	b.paths()
	if b.Left != 205 || b.Right != 206 || b.Legal(Move{X: 204, Jump: -1}) {
		t.Fatalf("unexpected takeoff range %d..%d", b.Left, b.Right)
	}
}

func TestJump(t *testing.T) {
	b := Board{Lava: 216, Winner: -1}
	b.Ammo[0][Rocket] = -1
	for x := range Width {
		b.Rock[x] = column{120, Height}
	}
	b.Miners[0], b.Miners[Crew] = Miner{100, 120, 100}, Miner{300, 120, 100}
	b.carve(100, 120, 18)
	b.Miners[0].Y = b.Rock[100].floor(120)
	b.begin()
	if b.Left <= 82 || b.Right >= 118 {
		t.Fatal("expected to be trapped in crater")
	}
	for _, m := range []Move{{X: 100, Jump: 2}, {X: 100, Jump: -2}, {X: b.Left - 1, Jump: 1}} {
		if b.Legal(m) {
			t.Fatalf("allowed %+v", m)
		}
	}
	for _, dir := range []int{-1, 1} {
		c := b
		m := Move{X: 100 + 2*dir, Jump: dir}
		want := c.Landings()[m.X-c.Left][(1+dir)/2]
		if !c.Legal(m) {
			t.Fatal("cannot escape crater")
		}
		s := c.Play(m)
		p := c.Miners[0]
		if p.Y != 120 || (p.X-100)*dir <= 18 || want != (Point{p.X, p.Y}) || s.Route[len(s.Route)-1] != want || s.Takeoff == 0 {
			t.Fatalf("bad landing: %+v %+v", p, s)
		}
		if !c.Jumped || c.Turn != 0 || c.Active != 0 || c.Ammo != b.Ammo || c.Legal(Move{X: p.X, Jump: -dir}) || c.Landings() != nil {
			t.Fatal("jump changed turn or allowed a second jump")
		}
		shot := Move{X: p.X, Angle: 80, Power: 60}
		if !c.Legal(shot) {
			t.Fatal("could not fire after landing")
		}
		c.Play(shot)
		if c.Jumped || c.Turn != 1 {
			t.Fatal("jump not reset")
		}
	}
	// A one-pixel thick roof must stop an ascending miner.
	for x := range Width {
		b.Rock[x] = column{105, 106, 120, Height}
	}
	b.Miners[0].Y = 120
	b.begin()
	m := Move{X: 100, Jump: 1}
	if !b.Legal(m) {
		t.Fatal("blocked horizontal hop")
	}
	c := b
	for _, p := range c.Play(m).Route {
		if p[1] < 114 {
			t.Fatal("tunneled through ceiling")
		}
	}
	for x := 101; x < Width; x++ {
		b.Rock[x] = nil
	}
	if b.Legal(m) {
		t.Fatal("allowed lava landing")
	}
}

func TestCaveFloors(t *testing.T) {
	b := New(51, true)
	for x := range Width {
		b.Rock[x] = column{85, 108, 170, Height}
	}
	b.Miners[0] = Miner{64, 85, 100}
	b.Miners[1] = Miner{72, 170, 100}
	b.Active = 1
	b.begin()
	for _, y := range b.Walk {
		if y != 170 {
			t.Fatal("walk through roof")
		}
	}
	v := volley{board: &b}
	v.blast(64, 85, 25, 0, 0, 0)
	for range 60 {
		v.integrate()
	}
	if b.Miners[0].Y != 170 {
		t.Fatal("did not fall through broken shelf")
	}
}

func TestTunnel(t *testing.T) {
	b := New(51, true)
	b.Rock[13] = column{110, Height}
	before := b
	b.carve(13, 165, 11)
	if !before.Rock[13].solid(165) || b.Rock[13].solid(165) || !b.Rock[13].solid(153) || !b.Rock[13].solid(177) {
		t.Fatal("circular cut changed original, roof or floor")
	}
}

func TestFormations(t *testing.T) {
	for seed := range 500 {
		b := New(uint32(seed), true)
		for i, p := range b.Charges {
			if p == (Point{}) || p[0]/(Width/2) != i/2 || !b.roomForCharge(p[0], p[1]) || p[1] >= b.Lava {
				t.Fatalf("bad dynamite placement at seed %d: %v", seed, p)
			}
		}
		overhangs := 0
		for _, c := range b.Rock {
			if len(c) >= 4 {
				overhangs++
			}
			for i, v := range c {
				if v < 0 || v > Height || i > 0 && c[i-1] >= v {
					t.Fatalf("overlapping strata %v", c)
				}
			}
		}
		if overhangs < 55 {
			t.Fatalf("flat terrain at seed %d", seed)
		}
		for _, p := range b.Cacti {
			if b.Rock[p[0]].floor(0) != p[1] {
				t.Fatalf("floating cactus at seed %d", seed)
			}
			for _, m := range b.Miners {
				if abs(m.X-p[0]) < 33 && abs(m.Y-p[1]) < 38 {
					t.Fatalf("cactus obscures spawn at seed %d", seed)
				}
			}
		}
		for i, m := range b.Miners {
			if m.HP != 100 || b.Rock[m.X].floor(m.Y) != m.Y || m.Y >= b.Lava {
				t.Fatalf("bad spawn %+v at seed %d", m, seed)
			}
			for _, other := range b.Miners[:i] {
				if abs(m.X-other.X) < 16 && abs(m.Y-other.Y) < 22 {
					t.Fatalf("players overlap on seed %d", seed)
				}
			}
		}
	}
}

func TestRotation(t *testing.T) {
	b := New(211, true)
	for side := range 2 {
		left := 0
		for _, m := range b.Miners[side*Crew : (side+1)*Crew] {
			if m.X < Width/2 {
				left++
			}
		}
		if left != 2 {
			t.Fatal("unbalanced crew")
		}
	}
	b.Miners[1].HP = 0
	for _, want := range []int{0, 4, 2, 5, 3, 6, 0, 7, 2, 4} {
		if b.Active != want {
			t.Fatalf("got miner %d want %d", b.Active, want)
		}
		b.Skip()
	}
}

func TestSuddenDeath(t *testing.T) {
	b := firingRange()
	b.Played = SuddenDeath - 1
	for range 24 {
		b.Skip()
	}
	if b.Lava != 216 {
		t.Fatal("turn count started early flooding")
	}
	b.Played = SuddenDeath
	for i := 1; i <= 15; i++ {
		b.Skip()
		if b.Lava != 216-5*i || b.Reason != "" {
			t.Fatalf("rise %d: lava %d outcome %q", i, b.Lava, b.Reason)
		}
	}
	safe, knockout := b, b
	b.Skip()
	if b.Reason != "Lava" || b.Winner != -1 {
		t.Fatal("simultaneous flooding must draw")
	}
	safe.Miners[0].Y = 135
	safe.Miners[Crew].Y = 136
	safe.Skip()
	if safe.Reason != "Lava" || safe.Winner != 0 || safe.Miners[0].HP != 100 {
		t.Fatal("high ground should save one crew")
	}
	knockout.Miners[Crew].HP = 0
	knockout.Skip()
	if knockout.Winner != 0 || knockout.Reason != "Knockout" || knockout.Lava != 141 {
		t.Fatal("flood undid a knockout")
	}
}
