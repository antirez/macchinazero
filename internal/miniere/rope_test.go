package miniere

import (
	"strings"
	"testing"
)

func TestRope(t *testing.T) {
	b := firingRange()
	if _, ok := b.Swing(60, 0, -1024, "4"); ok || b.Jumped {
		t.Fatal("casting into open sky must leave movement available")
	}
	b.Rock[60] = column{42, 54, 140, Height}
	for _, keys := range []string{"", "94", "2x", strings.Repeat("4", RopeTicks+1)} {
		if _, ok := b.Swing(60, 0, -1024, keys); ok || b.Jumped {
			t.Fatal("invalid input accepted")
		}
	}
	for _, dir := range []Point{{0, 0}, {0, 1}, {-1025, -1}, {-1, -1025}} {
		if _, ok := b.Swing(60, dir[0], dir[1], "4"); ok {
			t.Fatal("invalid direction accepted")
		}
	}
	s, ok := b.Swing(60, 0, -1024, strings.Repeat("1", RopeTicks))
	if !ok || s.Rope.Anchor != (Point{60, 53}) || s.Rope.Release != RopeTicks || s.Landing <= s.Rope.Release {
		t.Fatal("should hook onto the underside of the overhang and fall on release")
	}
	if s.Route[RopeTicks-1][1] < 62 || s.Route[RopeTicks-1][1] > 65 || b.Miners[0].Y != 140 {
		t.Fatal("reeling should stop at the roof and release onto the floor")
	}
	if _, ok := b.Swing(60, 0, -1, "4"); ok || b.Legal(Move{X: 60, Jump: 1}) || !b.Legal(Move{X: 60, Power: 50}) {
		t.Fatal("rope should consume movement, leaving the shot available")
	}
}

func TestRopeRelease(t *testing.T) {
	b := firingRange()
	ride := swing{pos: Point{106, 92}, x: 106, y: 92}
	for range 150 {
		if ride.tick(&b, 4, false) {
			break
		}
	}
	if ride.pos != (Point{113, 140}) {
		t.Fatal("expected to slide off the other miner", ride.pos)
	}
	// A short cast to the right carries the shooter off a broken ledge.
	b.Rock[60] = column{42, 54, 140, Height}
	for i := 62; i < Width; i++ {
		b.Rock[i] = column{}
	}
	s, ok := b.Swing(60, 0, -1024, strings.Repeat("5", 12))
	if !ok || b.Miners[0].HP != 0 || s.Route[s.Landing-1][1] < b.Lava || b.Winner != 1 {
		t.Fatal("a fall into lava must count as a loss")
	}
}

func TestRetreatRange(t *testing.T) {
	b := firingRange()
	b.Active = Crew
	b.Rock[65] = nil
	lo, walk := b.RetreatRange(0)
	if lo != 42 || lo+len(walk)-1 != 64 || b.Retreat(0, 65) != nil || b.Retreat(0, 41) != nil {
		t.Fatal("retreat should stop at the crater or the distance limit")
	}
	path := b.Retreat(0, 64)
	if path[len(path)-1] != (Point{64, 140}) || b.Miners[0].X != 64 || b.Active != Crew {
		t.Fatal("retreat moved the wrong miner")
	}
}

func TestRopeChain(t *testing.T) {
	b := firingRange()
	for x := range b.Rock {
		b.Rock[x] = column{42, 54, 140, Height}
	}
	keys := strings.Repeat("1", 18) + "999" + strings.Repeat("1", 18) + "99" + strings.Repeat("4", 12)
	for _, casts := range [][]Point{nil, {{0, -1024}}, {{0, 0}, {0, -1024}}, {{0, -1024}, {0, -1024}, {0, -1024}}} {
		if _, ok := b.SwingChain(60, 0, -1024, keys, casts); ok || b.Jumped {
			t.Fatal("invalid chain consumed movement", casts)
		}
	}
	s, ok := b.SwingChain(60, 0, -1024, keys, []Point{{0, -1024}, {0, -1024}})
	if !ok || !b.Jumped || len(s.Rope.Spans) != 3 {
		t.Fatal("valid chain rejected", s)
	}
	for i, want := range [][2]int{{0, 18}, {21, 39}, {41, 53}} {
		r := s.Rope.Spans[i]
		if r.Start != s.Takeoff+want[0] || r.Release != s.Takeoff+want[1] {
			t.Fatal("wrong rope span", r)
		}
	}
	if _, ok := b.SwingChain(60, 0, -1024, "4", nil); ok {
		t.Fatal("chain must consume one movement")
	}
}
