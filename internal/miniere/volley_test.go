package miniere

import (
	"reflect"
	"testing"
)

func firingRange() Board {
	b := Board{Lava: 216, Winner: -1}
	for i := range b.Rock {
		b.Rock[i] = column{140, Height}
	}
	for i := range b.Ammo[0] {
		b.Ammo[0][i] = 1
	}
	b.Miners[0] = Miner{60, 140, 100}
	b.Miners[Crew] = Miner{106, 140, 100}
	b.begin()
	b.Wind = 0
	return b
}

func TestBlastMotion(t *testing.T) {
	b := firingRange()
	shot := b.Play(Move{X: 60, Weapon: Rocket, Power: 80})
	if len(shot.Impacts) != 1 || len(shot.Tracks[Crew]) == 0 {
		t.Fatal("missing rocket blast or recoil")
	}
	track := shot.Tracks[Crew]
	high := 140
	for _, p := range track {
		high = min(high, p[2])
	}
	end := track[len(track)-1]
	m := b.Miners[Crew]
	if track[0][0] != shot.Impacts[0].At || high >= 136 || m.X <= 106 || end[1] != m.X || end[2] != m.Y || end[3] != m.HP || !b.Rock[m.X].solid(m.Y) {
		t.Fatalf("bad impulse, peak %d, end %v, target %+v", high, end, m)
	}
}

func TestOrdnance(t *testing.T) {
	for w := 0; w < Weapons; w++ {
		b := firingRange()
		// Put the grenade in an empty lane to test its timer.
		if w == Grenade {
			b.Miners[Crew].X = 460
		}
		if w == Vortex {
			b.Miners[Crew+1] = Miner{141, 140, 100}
		}
		if w == Rail {
			b.Miners[Crew+1] = Miner{150, 140, 100}
			for x := 80; x < 90; x++ {
				b.Rock[x] = column{50, Height}
			}
		}
		c := b
		m := Move{X: 60, Power: 64, Weapon: w, Target: 106}
		if w == Grenade {
			m.Angle = 35
		}
		shot := b.Play(m)
		c.shoot(m, nil, false)
		if !reflect.DeepEqual(b, c) {
			t.Fatalf("weapon %d: bot and replay disagree", w)
		}
		if w != Rocket && b.Ammo[0][w] != 0 {
			t.Fatalf("weapon %d: incorrect ammo", w)
		}
		var bursts []Impact
		var bounces, cuts int
		previous := 0
		for _, e := range shot.Impacts {
			if e.At < previous || e.At > shot.Frames+48 {
				t.Fatalf("weapon %d: events out of order", w)
			}
			previous = e.At
			switch e.Effect {
			case "blast":
				bursts = append(bursts, e)
			case "bounce":
				bounces++
			case "bore":
				cuts++
			}
		}
		switch w {
		case Banana:
			if len(bursts) < 3 || bursts[1].At <= bursts[0].At {
				t.Fatal("missing secondary bursts")
			}
		case Scatter:
			if len(shot.Flights) != 5 || len(bursts) < 2 {
				t.Fatal("missing volley")
			}
		case Drill:
			if cuts < 4 || len(bursts) != 1 || bursts[0].Y != 158 {
				t.Fatalf("bad bore: %v", shot.Impacts)
			}
		case Grenade:
			if bounces == 0 || len(bursts) != 1 || bursts[0].At != 120 {
				t.Fatalf("bad grenade fuse: %v", shot.Impacts)
			}
		case Vortex:
			if len(bursts) != 1 || bursts[0].At-shot.Impacts[0].At != 36 || b.Miners[Crew+1].X >= 141 {
				t.Fatal("failed to draw in nearby miner")
			}
		case Rail:
			if cuts == 0 || b.Rock[84].solid(136) || b.Miners[Crew].HP != 51 || b.Miners[Crew+1].HP != 51 {
				t.Fatal("rail failed to pierce once per target")
			}
		case Meteors:
			if len(bursts) != 3 || bursts[0].At >= bursts[1].At || bursts[1].At >= bursts[2].At {
				t.Fatalf("bad salvo: %v", bursts)
			}
		}
	}
}

func TestMinerFallsOnHelmet(t *testing.T) {
	b := firingRange()
	b.Miners[0].X = b.Miners[Crew].X
	b.Miners[0].Y = 101
	v := volley{board: &b, moving: true}
	for i := 0; i < 80 && v.moving; i++ {
		v.integrate()
	}
	m := b.Miners[0]
	if v.moving || m.Y != 140 || b.occupied(m.X, m.Y) {
		t.Fatalf("miners stacked after a fall: %+v", b.Miners)
	}
}

func TestMinerFallsBetweenHelmets(t *testing.T) {
	b := firingRange()
	b.Miners[0] = Miner{122, 101, 100}
	b.Miners[1] = Miner{129, 140, 100}
	b.Miners[Crew] = Miner{120, 140, 100}
	v := volley{board: &b, moving: true}
	for i := 0; i < 80 && v.moving; i++ {
		v.integrate()
	}
	m := b.Miners[0]
	if v.moving || m.Y != 140 || m.X > 113 {
		t.Fatalf("miner failed to slide off the nearer edge: %+v", m)
	}
}

func TestDynamite(t *testing.T) {
	// A low rocket hits the near charge. Its delayed blast reaches the
	// other one, after all rounds have stopped. Reverse the array to
	// exercise ignition of a charge already visited in this frame.
	for _, near := range []int{0, 1} {
		b := firingRange()
		b.Miners[Crew] = Miner{136, 140, 100}
		b.Charges[near], b.Charges[1-near] = Point{100, 150}, Point{120, 150}
		start := b
		m := Move{X: 60, Weapon: Rocket, Power: 100, Angle: -4}
		s := b.Play(m)
		var lit, bursts []int
		for _, e := range s.Impacts {
			if e.Effect == "fuse" {
				lit = append(lit, e.At)
			}
			if e.Effect == "blast" && e.R == 22 {
				bursts = append(bursts, e.At)
			}
		}
		if len(lit) != 2 || len(bursts) != 2 || lit[1] != lit[0]+18 || bursts[0] != lit[1] || bursts[1] != lit[1]+18 || s.Frames <= bursts[1] {
			t.Fatalf("incomplete chain: %v", s.Impacts)
		}
		if b.Charges != ([4]Point{}) || b.Miners[Crew].HP >= 100 || b.Rock[120].solid(150) {
			t.Fatal("chain didn't affect terrain and miner")
		}
		start.shoot(m, nil, false)
		if !reflect.DeepEqual(b, start) {
			t.Fatal("CPU disagreed with replay")
		}
	}
	b := firingRange()
	b.Charges[0] = Point{106, 158}
	shot := b.Play(Move{X: 60, Weapon: Drill, Target: 106, Power: 100})
	n := 0
	for _, e := range shot.Impacts {
		if e.Effect == "fuse" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("repeated drilling lit %d fuses", n)
	}
}

func TestGrenadeFuse(t *testing.T) {
	for seconds := -1; seconds <= 4; seconds++ {
		b := firingRange()
		b.Miners[Crew].X = 460
		m := Move{X: 60, Weapon: Grenade, Power: 42, Angle: 27, Fuse: seconds}
		if b.Legal(m) != (seconds >= 0 && seconds <= 3) {
			t.Fatalf("fuse %d", seconds)
		}
		if !b.Legal(m) {
			continue
		}
		shot := b.Play(m)
		want := seconds
		if want == 0 {
			want = 2
		}
		e := shot.Impacts[len(shot.Impacts)-1]
		if e.Effect != "blast" || e.At != want*60 || shot.Fuse != want {
			t.Fatalf("fuse %d: %v", seconds, e)
		}
	}
	b := firingRange()
	if b.Legal(Move{X: 60, Weapon: Rocket, Power: 42, Fuse: 1}) {
		t.Fatal("accepted fuse on a rocket")
	}
}
