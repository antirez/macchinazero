package main

import (
	"bytes"
	"encoding/json"
	"math"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
	"macchinazero.com/internal/miniere"
)

func minePlayers(t *testing.T) (*request, *request) {
	t.Helper()
	s := testStore(t)
	now := time.Now().Unix()
	player := func(name string) *request {
		founder(t, s, name)
		q := authorRequest(t, s, name, now)
		q.CSRF = token()
		return q
	}
	return player("orso"), player("talpa")
}

func mineAction(t *testing.T, q *request, op, id string) mineView {
	t.Helper()
	w := httptest.NewRecorder()
	q.w = w
	q.r.URL.Path = "/miniere"
	if op == "poll" || op == "ready" {
		q.r.URL.Path += "/poll"
	}
	f := url.Values{"op": {op}, "id": {id}, "ticket": {q.issue("miniere", q.CSRF, q.Now)}}
	must(t, q.playMine(f))
	v := mineView{mineRound: &mineRound{}}
	must(t, json.Unmarshal(w.Body.Bytes(), &v))
	return v
}

func TestMiniereEntry(t *testing.T) {
	a, b := minePlayers(t)
	waiting := mineAction(t, a, "join", "")
	if waiting.Status != "waiting" || waiting.Paired {
		t.Fatal("missing queue")
	}
	mineAction(t, a, "cancel", waiting.ID)
	waiting = mineAction(t, a, "join", "")
	pair := mineAction(t, b, "join", "")
	if pair.Status != "waiting" || !pair.Paired || pair.ID != waiting.ID {
		t.Fatal("started without confirmation")
	}
	mineAction(t, b, "ready", pair.ID)
	balance(t, a.store, "orso", 4096)
	balance(t, a.store, "talpa", 4096)
	// Either participant can spend elsewhere before the queue matches.
	_, err := a.do("HSET", a.prefix+"u:talpa", "balance", 4)
	must(t, err)
	_, err = a.mineState("ready", pair.ID, &mineRound{Board: miniere.New(7, false)}, 0)
	refused(t, err)
	balance(t, a.store, "orso", 4096)
	balance(t, a.store, "talpa", 4)
	if mineAction(t, a, "poll", pair.ID).Status != "lobby" {
		t.Fatal("left in queue")
	}
	_, err = b.mineState("join", token(), nil, 0)
	refused(t, err)
}

func TestMiniereLobbySignals(t *testing.T) {
	a, b := minePlayers(t)
	for _, cancel := range []*request{a, b} {
		id := mineAction(t, a, "join", "").ID
		// Waiting is renewable. The short expiry only reclaims an abandoned seat.
		key := a.prefix + "miniere:1:waiting"
		_, err := a.do("EXPIRE", key, 2)
		must(t, err)
		if v := mineAction(t, a, "poll", id); v.Status != "waiting" || v.Paired {
			t.Fatal("announced a rival for an empty queue")
		}
		ttl, err := redis.Int(a.do("TTL", key))
		must(t, err)
		if ttl < 7 {
			t.Fatal("poll did not renew waiting seat")
		}
		mineAction(t, b, "join", "")
		for _, player := range []*request{a, b, a} {
			v := mineAction(t, player, "poll", id)
			if v.Status != "waiting" || !v.Paired || v.ID != id {
				t.Fatal("both players should see the pairing before anyone pays")
			}
		}
		mineAction(t, cancel, "cancel", id)
		for _, player := range []*request{a, b} {
			if v := mineAction(t, player, "ready", id); v.Status != "lobby" || v.Paired {
				t.Fatal("late confirmation revived a cancelled match")
			}
		}
		balance(t, a.store, "orso", 4096)
		balance(t, a.store, "talpa", 4096)
	}
}

func TestMiniereSettlement(t *testing.T) {
	a, b := minePlayers(t)
	waiting := mineAction(t, a, "join", "")
	mineAction(t, b, "join", "")
	round := mineRound{Board: miniere.New(42, false), Ready: a.Now, Deadline: a.Now + mineTurnSeconds}
	// Repeated confirmations from two tabs, then concurrent results. Only
	// the result that wins the revision race may touch either ledger.
	race := func(op string) {
		errs := make(chan error, 8)
		for i := range cap(errs) {
			q := a
			if op == "save" && i%2 == 1 {
				q = b
			}
			go func() {
				_, err := q.mineState(op, waiting.ID, &round, 0)
				errs <- err
			}()
		}
		for range cap(errs) {
			must(t, <-errs)
		}
	}
	race("ready")
	balance(t, a.store, "orso", 4091)
	balance(t, a.store, "talpa", 4091)
	v := mineAction(t, b, "poll", waiting.ID)
	if v.Status != "play" || v.You != 1 || v.Rev != 0 || v.Practice {
		t.Fatal("bad second seat")
	}
	round.Board.Winner, round.Board.Reason = 1, "Knockout"
	race("save")
	round.Board.Winner = 0
	_, err := a.mineState("save", waiting.ID, &round, 1)
	must(t, err)
	balance(t, a.store, "orso", 4091)
	balance(t, a.store, "talpa", 4099)
	for i, q := range []*request{a, b} {
		got := mineAction(t, q, "poll", "").Elo
		delta := -16 + 32*i
		if got == nil || *got != (mineElo{1200 + delta, delta}) {
			t.Fatalf("reconnected seat %d has Elo %+v", i, got)
		}
	}
	row := onlyMineMatch(t, a)
	if row["reason"] != "Knockout" || row["winner"] != "1" || row["seed"] != "42" ||
		row["seats"] != num(a.User.Serial)+":1200:-16,"+num(b.User.Serial)+":1200:16" {
		t.Fatalf("wrong match record: %v", row)
	}
	for i, who := range []string{"orso", "talpa"} {
		n, err := redis.Int(a.do("LLEN", a.prefix+"transactions:"+who))
		must(t, err)
		if n != 2+i {
			t.Fatalf("ledger length %d for %s", n, who)
		}
	}
	mineAction(t, b, "dismiss", waiting.ID)
	if mineAction(t, a, "poll", waiting.ID).Board.Winner != 1 {
		t.Fatal("result unavailable to opponent")
	}
	mineAction(t, a, "dismiss", waiting.ID)
	_, err = a.mineState("join", waiting.ID, nil, 0)
	refused(t, err)
}

func TestMinierePractice(t *testing.T) {
	a, b := minePlayers(t)
	for _, q := range []*request{a, b} {
		if q == b {
			q.User = nil
			q.r.URL.Path = "/miniere"
			refused(t, q.playMine(url.Values{"op": {"join"}}))
		}
		v := mineAction(t, q, "practice", "")
		if !v.Practice || v.Board.Side() != 0 {
			t.Fatal("bad practice")
		}
		x := num(int64(v.Board.Miners[0].X))
		shot := url.Values{"op": {"fire"}, "id": {v.ID}, "rev": {"0"}, "x": {x}, "angle": {"20"}, "power": {"90"}, "target": {"50"}, "weapon": {"1"}}
		must(t, q.playMine(shot))
		must(t, q.playMine(shot))
		next := mineAction(t, q, "poll", v.ID)
		if next.Rev != 1 || next.Board.Ammo[0][1] != 1 {
			t.Fatal("duplicate shot")
		}
		if next.Last == nil || (next.Ready-q.Now)*60 < int64(next.Last.End) {
			t.Fatal("CPU can interrupt damage replay")
		}
		reload := mineAction(t, q, "poll", "")
		if next.Original != nil || reload.Original == nil {
			t.Fatal("expected the original cliffs only on reconnect")
		}
		for i, col := range v.Board.Rock {
			if !slices.Equal(col, reload.Original[i]) {
				t.Fatal("reconnected to a different mine")
			}
		}
		q.Now = next.Ready
		reply := mineAction(t, q, "poll", v.ID)
		if reply.Board.Jumped {
			q.Now = reply.Ready
			reply = mineAction(t, q, "poll", v.ID)
		}
		if reply.Board.Side() != 0 {
			t.Fatal("missing CPU move")
		}
		mineAction(t, q, "leave", v.ID)
	}
	balance(t, a.store, "orso", 4096)
	balance(t, a.store, "talpa", 4096)
	n, err := redis.Int(a.do("EXISTS", a.prefix+"miniere:1:elo", a.prefix+"miniere:1:matches"))
	must(t, err)
	if n != 0 {
		t.Fatal("practice changed ratings or match history")
	}
}

func TestMiniereTimeout(t *testing.T) {
	a, b := minePlayers(t)
	waiting := mineAction(t, a, "join", "")
	mineAction(t, b, "join", "")
	v := mineAction(t, a, "ready", waiting.ID)
	first := v.Board.Side()
	wrong := []*request{b, a}[first]
	if v.Deadline-v.Ready != 45 {
		t.Fatal("opening turn should last 45 seconds")
	}
	wrong.r.URL.Path = "/miniere"
	refused(t, wrong.playMine(url.Values{"op": {"fire"}, "id": {v.ID}, "rev": {"0"}}))
	// Both browsers keep polling, neither takes a shot.
	pass := func() {
		b.Now = v.Deadline - 1
		mineAction(t, b, "poll", v.ID)
		a.Now = v.Deadline
		v = mineAction(t, a, "poll", v.ID)
	}
	for i := 1; i <= 10; i++ {
		pass()
		if v.Board.Reason != "" || v.Out != 0 || v.Actor != first^(i%2) ||
			v.Board.Turn != i || v.Rev != i || v.Deadline != a.Now+mineTurnSeconds || v.Board.Played != int64(mineTurnSeconds*i) {
			t.Fatalf("miss %d: turn %d, actor %d, reason %q", i, v.Board.Turn, v.Actor, v.Board.Reason)
		}
	}
	for _, k := range []string{"elo", "matches"} {
		exists, err := redis.Bool(a.do("EXISTS", a.prefix+"miniere:1:"+k))
		must(t, err)
		if exists {
			t.Fatalf("skipped turns wrote %s", k)
		}
	}
	balance(t, a.store, v.Players[first], 4091)
	balance(t, a.store, v.Players[1-first], 4091)
	b.Now = a.Now
	if back := mineAction(t, b, "poll", ""); back.ID != v.ID || back.Seat != 1 || back.Rev != v.Rev {
		t.Fatal("lost seat after repeated timeouts")
	}
	// Even a completely idle match still ends through normal sudden death.
	for i := 0; i < 60 && v.Board.Reason == ""; i++ {
		pass()
	}
	if v.Board.Reason != "Lava" || v.ChatUntil != a.Now+120 || onlyMineMatch(t, a)["reason"] != "Lava" {
		t.Fatalf("idle match ended with %q", v.Board.Reason)
	}
}

func TestMiniereDisconnectedTurns(t *testing.T) {
	a, b := minePlayers(t)
	id := mineAction(t, a, "join", "").ID
	mineAction(t, b, "join", "")
	v := mineAction(t, a, "ready", id)
	first := v.Actor
	absent, present := []*request{a, b}[first], []*request{b, a}[first]
	pass := func() {
		present.Now = v.Deadline
		v = mineAction(t, present, "poll", id)
	}
	// Miss twice, then reconnect while the other player is up.
	pass()
	pass()
	pass()
	absent.Now = v.Ready + 2
	if got := mineAction(t, absent, "poll", ""); got.ID != id || got.Board.Reason != "" {
		t.Fatal("could not rejoin after two disconnected turns")
	}
	pass()
	for i := 1; i <= 3; i++ {
		pass()
		if i < 3 {
			if v.Board.Reason != "" || v.Actor != 1-first || v.Out != 0 {
				t.Fatalf("premature loss on offline turn %d", i)
			}
			pass()
		}
	}
	if v.Board.Reason != "Disconnected" || v.Board.Winner != 1-first || v.ChatUntil != present.Now+120 {
		t.Fatal("the third consecutive offline miss should forfeit the duel")
	}
	balance(t, a.store, v.Players[first], 4091)
	balance(t, a.store, v.Players[1-first], 4099)
	if onlyMineMatch(t, present)["reason"] != "Disconnected" {
		t.Fatal("wrong disconnect result")
	}
}

func TestMiniereReconnectDuringForfeit(t *testing.T) {
	a, b := minePlayers(t)
	id := mineAction(t, a, "join", "").ID
	mineAction(t, b, "join", "")
	v := mineAction(t, a, "ready", id)
	away, other := []*request{a, b}[v.Actor], []*request{b, a}[v.Actor]
	for range 4 {
		other.Now = v.Deadline
		v = mineAction(t, other, "poll", id)
	}
	other.Now = v.Deadline
	stale, err := other.mineState("poll", id, nil, 0)
	must(t, err)
	changed, err := stale.advance("poll", nil)
	must(t, err)
	if !changed || stale.Board.Reason != "Disconnected" {
		t.Fatal("expected a pending third miss")
	}
	// The live stream reconnects after the poll read, before settlement.
	away.Now = other.Now
	_, err = away.mineState("live", id, nil, 0)
	must(t, err)
	got, err := other.mineState("save", id, stale.mineRound, stale.Rev)
	must(t, err)
	if got.Status != "retry" {
		t.Fatal("stale forfeit was accepted")
	}
	v = mineAction(t, other, "poll", id)
	if v.Board.Reason != "" || v.Rev != 5 || v.Actor == stale.Actor || v.ChatUntil != 0 {
		t.Fatal("reconnection failed to prevent stale settlement")
	}
	balance(t, a.store, "orso", 4091)
	balance(t, a.store, "talpa", 4091)
}

func TestMiniereRejoinAfterMiss(t *testing.T) {
	a, b := minePlayers(t)
	id := mineAction(t, a, "join", "").ID
	mineAction(t, b, "join", "")
	round := mineRound{Board: miniere.New(42, true), Ready: a.Now, Deadline: a.Now + mineTurnSeconds}
	_, err := a.mineState("ready", id, &round, 0)
	must(t, err)

	// No requests for over two turns. Give the returning opponent a full
	// turn instead of charging both players for time spent out of game.
	b.Now += 2*mineTurnSeconds + 10
	v := mineAction(t, b, "poll", id)
	if v.Board.Turn != 1 || v.Board.Side() != 1 || v.Deadline != b.Now+mineTurnSeconds || v.Board.Played != mineTurnSeconds {
		t.Fatal("wrong turn after both browsers were suspended")
	}
	shoot := func(q *request, rev string) {
		q.r.URL.Path = "/miniere"
		x := num(int64(v.Board.Miners[v.Board.Active].X))
		must(t, q.playMine(url.Values{"op": {"fire"}, "id": {id}, "rev": {rev},
			"x": {x}, "angle": {"45"}, "weapon": {"6"}, "power": {"100"}, "target": {"0"}}))
	}
	shoot(b, "1")
	v = mineAction(t, b, "poll", id)
	if v.Rev != 2 || v.Retreat == nil {
		t.Fatal("missing retreat after opponent fired")
	}
	// No retreat submitted. The reconnecting player must be able to
	// fire, but neither a late shot nor a retry should take a turn.
	a.Now = v.Ready
	shoot(a, "0")
	v = mineAction(t, a, "poll", id)
	if v.Rev != 2 || v.Retreat != nil || v.Actor != 0 || v.Deadline != a.Now+mineTurnSeconds {
		t.Fatal("late shot or expired retreat affected the next turn")
	}
	shoot(a, "2")
	shoot(a, "2")
	v = mineAction(t, a, "poll", id)
	if v.Board.Turn != 3 || v.Rev != 3 || v.Board.Reason != "" {
		t.Fatal("reconnecting and firing should advance exactly once")
	}
	balance(t, a.store, "orso", 4091)
	balance(t, a.store, "talpa", 4091)
}

func TestMiniereLateLeave(t *testing.T) {
	a, b := minePlayers(t)
	id := mineAction(t, a, "join", "").ID
	mineAction(t, b, "join", "")
	v := mineAction(t, a, "ready", id)
	first := v.Board.Side()
	rival := []*request{b, a}[first]
	for i := range 2 {
		rival.Now = v.Deadline
		v = mineAction(t, rival, "poll", id)
		if v.Board.Turn != i+1 || v.Deadline != rival.Now+mineTurnSeconds || v.Board.Reason != "" {
			t.Fatal("first miss did not give the other player a full turn")
		}
	}
	rival.Now = v.Deadline
	v = mineAction(t, rival, "leave", id)
	if v.Board.Reason != "Forfeit" || v.Board.Winner != first {
		t.Fatal("Leave should forfeit the requesting player's seat even at the opponent's deadline")
	}
	balance(t, a.store, v.Players[first], 4099)
	balance(t, a.store, v.Players[1-first], 4091)
}

func TestMiniereDraw(t *testing.T) {
	a, b := minePlayers(t)
	_, err := a.do("ZADD", a.prefix+"miniere:1:elo", 1600, "orso")
	must(t, err)
	waiting := mineAction(t, a, "join", "")
	mineAction(t, b, "join", "")
	v := mineAction(t, a, "ready", waiting.ID)
	v.Board.Winner, v.Board.Reason = -1, "Knockout"
	end, err := a.mineState("save", v.ID, v.mineRound, v.Rev)
	must(t, err)
	if v.Balance != 4091 || v.BalanceSeq != 2 || end.Balance != 4095 || end.BalanceSeq != 3 {
		t.Fatal("match entry and payout must carry their own balance and ledger sequence")
	}
	if end.Elo == nil || *end.Elo != (mineElo{1587, -13}) || mineAction(t, b, "poll", v.ID).Elo.Rating != 1213 {
		t.Fatal("draw against a stronger opponent should increase Elo")
	}
	balance(t, a.store, "orso", 4095)
	balance(t, a.store, "talpa", 4095)
}

func TestMiniereJump(t *testing.T) {
	a, b := minePlayers(t)
	id := mineAction(t, a, "join", "").ID
	mineAction(t, b, "join", "")
	round := mineRound{Board: miniere.New(42, true), Ready: a.Now, Deadline: a.Now + mineTurnSeconds}
	_, err := a.mineState("ready", id, &round, 0)
	must(t, err)
	v := mineAction(t, a, "poll", id)
	if len(v.Landings) != len(v.Board.Walk) || len(mineAction(t, b, "poll", id).Landings) != 0 {
		t.Fatal("wrong seat for landing hints")
	}
	f := url.Values{"op": {"jump"}, "id": {id}, "rev": {"0"}}
	var landing miniere.Point
	for i, pair := range v.Landings {
		for j, p := range pair {
			if p[0] != 0 {
				landing = p
				f.Set("dir", num(int64(2*j-1)))
				f.Set("x", num(int64(i+v.Board.Left)))
			}
		}
	}
	if landing[0] == 0 {
		t.Fatal("no jump available")
	}
	a.r.URL.Path, b.r.URL.Path = "/miniere", "/miniere"
	refused(t, b.playMine(f))
	dir := f.Get("dir")
	for _, d := range []string{"", "0", "2", "-123"} {
		f.Set("dir", d)
		refused(t, a.playMine(f))
	}
	f.Set("dir", dir)
	a.Now += 8
	must(t, a.playMine(f))
	must(t, a.playMine(f)) // Retry with stale rev.
	v = mineAction(t, a, "poll", id)
	m := v.Board.Miners[v.Board.Active]
	if v.Rev != 1 || !v.Board.Jumped || v.Deadline != round.Deadline || v.Ready != round.Ready || v.Board.Played != 0 ||
		v.Board.Turn != 0 || v.Board.Ammo != round.Board.Ammo || m.X != landing[0] || m.Y != landing[1] || len(v.Landings) != 0 {
		t.Fatal("jump did not preserve the turn")
	}
	f.Set("rev", "1")
	f.Set("x", num(int64(m.X)))
	a.r.URL.Path = "/miniere"
	refused(t, a.playMine(f))
	shot := url.Values{"op": {"fire"}, "id": {id}, "rev": {"1"}, "x": {f.Get("x")}, "angle": {"65"}, "weapon": {"0"}, "power": {"66"}, "target": {"0"}}
	a.Now = round.Ready + 44 // A jump still leaves the rest of the 45-second turn.
	must(t, a.playMine(shot))
	replay := mineAction(t, b, "poll", id)
	if replay.Rev != 2 || replay.Board.Turn != 1 || replay.Board.Played != 44 || replay.Board.Jumped || replay.Last.Landing != len(v.Last.Route) || replay.Last.Route[replay.Last.Landing-1] != landing {
		t.Fatal("missing jump in rival replay")
	}
	if (replay.Ready-a.Now)*60 < int64(replay.Last.End) || replay.Deadline != replay.Ready+mineTurnSeconds {
		t.Fatal("replay eats into the next player's turn")
	}
	balance(t, a.store, "orso", 4091)
	balance(t, a.store, "talpa", 4091)
}

func TestMiniereRopeAndRetreat(t *testing.T) {
	a, b := minePlayers(t)
	id := mineAction(t, a, "join", "").ID
	mineAction(t, b, "join", "")
	round := mineRound{Board: miniere.New(42, true), Ready: a.Now, Deadline: a.Now + mineTurnSeconds}
	_, err := a.mineState("ready", id, &round, 0)
	must(t, err)
	x := num(int64(round.Board.Miners[0].X))
	view := mineAction(t, a, "poll", id)
	if _, ok := view.frame(x + ",90,8,0,0,1,118,53,118,2"); ok {
		t.Fatal("rope attached to empty sky shown to spectators")
	}
	for _, anchor := range []string{"107,40", "0,0"} {
		if _, ok := view.frame(x + ",140,8,0,0,1,118,53," + anchor); !ok {
			t.Fatal("valid rope movement hidden from spectators", anchor)
		}
	}
	a.r.URL.Path, b.r.URL.Path = "/miniere", "/miniere"
	f := url.Values{"op": {"rope"}, "id": {id}, "rev": {"0"}, "x": {x}, "dx": {"0"}, "dy": {"-1024"}, "keys": {"111111111"}}
	refused(t, a.playMine(f)) // No rock straight above the starting miner.
	f.Set("dx", "-784")       // The rock face to the left, at 140 degrees.
	f.Set("dy", "-658")
	refused(t, b.playMine(f))
	must(t, a.playMine(f))
	must(t, a.playMine(f)) // Stale retry.
	v := mineAction(t, b, "poll", id)
	if v.Rev != 1 || !v.Board.Jumped || v.Last.Rope == nil || v.Board.Turn != 0 || v.Deadline != round.Deadline {
		t.Fatal("rope consumed or extended the turn")
	}
	chatPage(t, a, id, 0, "still on the rope", "paused")
	chatPage(t, b, id, 0, "nice swing", "ok")
	f.Set("rev", "1")
	refused(t, a.playMine(f))
	fire := url.Values{"op": {"fire"}, "id": {id}, "rev": {"1"}, "x": {x}, "angle": {"45"}, "weapon": {"3"}, "power": {"100"}, "target": {"240"}}
	refused(t, a.playMine(fire)) // The drill is locked even after a rope ride.
	fire.Set("weapon", "6")
	must(t, a.playMine(fire))
	v = mineAction(t, b, "poll", id)
	if v.Rev != 2 || v.Last.Rope == nil || v.Last.End == 0 || v.Retreat == nil || v.Board.Turn != 1 {
		t.Fatal("shot should include the ride and offer a retreat")
	}
	to := v.Retreat.Left
	if to == v.Board.Miners[0].X {
		to++
	}
	exit := url.Values{"op": {"retreat"}, "id": {id}, "rev": {"2"}, "x": {num(int64(to))}}
	a.Now, b.Now = v.Retreat.At, v.Retreat.At
	chatPage(t, a, id, 0, "", "paused")
	chatPage(t, b, id, 1, "", "ok")
	b.r.URL.Path = "/miniere"
	refused(t, b.playMine(exit))
	exit.Set("x", "-1")
	refused(t, a.playMine(exit))
	exit.Set("x", num(int64(to)))
	must(t, a.playMine(exit))
	must(t, a.playMine(exit))
	v = mineAction(t, b, "poll", id)
	if v.Rev != 3 || v.Retreat != nil || v.Board.Miners[0].X != to || len(v.Last.Exit) == 0 ||
		v.Board.Turn != 1 || v.Board.Side() != 1 || v.Deadline != v.Ready+mineTurnSeconds {
		t.Fatal("retreat must preserve the rival's full turn")
	}
	a.Now, b.Now = v.Ready, v.Ready
	chatPage(t, a, id, 0, "", "ok")
	chatPage(t, b, id, 1, "", "paused")
}

func TestMiniereLavaClock(t *testing.T) {
	a, b := minePlayers(t)
	id := mineAction(t, a, "join", "").ID
	mineAction(t, b, "join", "")
	round := mineRound{Board: miniere.New(42, true), Ready: a.Now, Deadline: a.Now + mineTurnSeconds}
	round.Board.Played = miniere.SuddenDeath - mineTurnSeconds - 1
	_, err := a.mineState("ready", id, &round, 0)
	must(t, err)
	a.Now = round.Deadline
	v := mineAction(t, a, "poll", id)
	if v.Board.Lava != 216 || v.Board.Played != 599 {
		t.Fatal("wrong clock after a missed turn")
	}
	b.Now = v.Ready + 1
	b.r.URL.Path = "/miniere"
	f := url.Values{"op": {"fire"}, "id": {id}, "rev": {"1"}, "x": {num(int64(v.Board.Miners[v.Board.Active].X))}, "angle": {"90"}, "weapon": {"6"}, "power": {"100"}, "target": {"0"}}
	must(t, b.playMine(f))
	must(t, b.playMine(f))
	v = mineAction(t, b, "poll", "")
	if v.Board.Lava != 211 || v.Board.Played != 600 || v.Rev != 2 {
		t.Fatal("duplicate or missing rise after a shot")
	}
	a.Now = v.Ready - 1
	if got := mineAction(t, a, "poll", id); got.Board.Lava != 211 || got.Rev != 2 {
		t.Fatal("rise during replay or retreat")
	}
	b.Now = v.Deadline
	v = mineAction(t, b, "poll", id)
	if v.Board.Reason != "" || v.Board.Lava != 206 || v.Board.Turn != 3 {
		t.Fatal("a second missed turn should still raise the lava once")
	}
}

func TestMiniereExistingRoom(t *testing.T) {
	a, _ := minePlayers(t)
	v := mineAction(t, a, "practice", "")
	key := a.prefix + "miniere:1:game:" + v.ID
	for _, turn := range []int{8, 18} {
		v.Board.Turn = turn
		raw, err := json.Marshal(v.mineRound)
		must(t, err)
		raw = bytes.Replace(raw, []byte(`"Played":0,`), nil, 1)
		_, err = a.do("HSET", key, "state", raw)
		must(t, err)
		got := mineAction(t, a, "poll", v.ID)
		if got.Board.Played != int64(min(turn, 16))*miniere.SuddenDeath/16 {
			t.Fatalf("clock reset at turn %d", turn)
		}
	}
}

func TestMiniereRopePrediction(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no JavaScript runtime")
	}
	var cases []any
	for seed := range 12 {
		b := miniere.New(uint32(seed), true)
		for _, angle := range []int{5, 10, 30, 45, 70, 90, 106, 130, 140, 145, 150, 170} {
			r := float64(angle) * math.Pi / 180
			dx, dy := int(math.Floor(math.Cos(r)*1024+.5)), -int(math.Floor(math.Sin(r)*1024+.5))
			keys := strings.Repeat("2", 16) + strings.Repeat("0", 25) + "345678"
			if seed%3 == 0 {
				keys = strings.Repeat("1", miniere.RopeTicks)
			}
			board := b
			if shot, ok := board.Swing(b.Miners[b.Active].X, dx, dy, keys); ok {
				cases = append(cases, []any{b, angle, keys, shot})
			}
		}
	}
	if len(cases) < 20 {
		t.Fatal("too few valid rope paths")
	}
	data, err := json.Marshal(cases)
	must(t, err)
	const test = `
import fs from 'node:fs';
import assert from 'node:assert/strict';
const src=fs.readFileSync('web/miniere-rope.js').toString('base64');
const {Swing,hook}=await import('data:text/javascript;base64,'+src);
const empty={Rock:Array.from({length:200},()=>[])};
assert.equal(hook(empty,100,150,90),undefined);
assert.equal(hook(empty,100,150,70),undefined);
empty.Rock[100]=[40,50,110,120];
assert.deepEqual(hook(empty,100,150,90).anchor,[100,119]);
for(const [b,angle,keys,s] of JSON.parse(fs.readFileSync(0,'utf8'))){
  const {X,Y}=b.Miners[b.Active], h=hook(b,X,Y,angle);
  assert.deepEqual(h.anchor,s.Rope.Anchor);
  const ride=new Swing(b,X,Y,h);
  for(let i=0;i<s.Landing;i++){
    if(i===keys.length)ride.attached=false;
    const k=+(keys[i]??4);
    const done=ride.step(k%3-1,Math.floor(k/3)-1);
    assert.deepEqual([ride.x,ride.y],s.Route[i]);
    assert.equal(done,i===s.Landing-1);
  }
}`
	cmd := exec.Command(node, "--input-type=module", "-e", test)
	cmd.Stdin = bytes.NewReader(data)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestMiniereTeleport(t *testing.T) {
	v, players := mineTeam(t, 4)
	a, other := players[v.Actor], players[v.Actor+2]
	v = mineAction(t, a, "poll", v.ID)
	b := &v.Board
	actor := b.Active
	x := b.Miners[actor].X
	var target miniere.Point
	for col, rock := range b.Rock {
		if len(rock) > 0 && b.CanTeleport(col, rock[0]) {
			target = miniere.Point{col, rock[0]}
			break
		}
	}
	if target == (miniere.Point{}) {
		t.Fatal("no free ledge")
	}
	n := func(i int) string { return num(int64(i)) }
	pose := n(x) + ",45,9," + n(target[0]) + ",0,0,0,"
	if _, ok := v.frame(pose + n(target[1]) + ",0,0"); !ok {
		t.Fatal("valid teleport marker rejected")
	}
	if _, ok := v.frame(pose + "0,0,0"); ok {
		t.Fatal("floating teleport marker accepted")
	}
	f := url.Values{"op": {"fire"}, "id": {v.ID}, "rev": {n(v.Rev)}, "weapon": {"9"}, "x": {n(x)}, "angle": {"45"}, "power": {"100"}, "target": {n(target[0])}}
	a.r.URL.Path, other.r.URL.Path = "/miniere", "/miniere"
	refused(t, a.playMine(f))
	f.Set("targetY", "999")
	refused(t, a.playMine(f))
	f.Set("targetY", n(target[1]))
	refused(t, other.playMine(f))
	must(t, a.playMine(f))
	must(t, a.playMine(f)) // Retry after a lost response.
	got := mineAction(t, other, "poll", "")
	m := got.Board.Miners[actor]
	if got.Rev != v.Rev+1 || got.Board.Turn != 1 || !got.Board.Teleported[b.Side()] || got.Retreat != nil || got.Last != nil ||
		got.Actor%2 == v.Actor%2 || got.LastSeat != v.Actor || got.Deadline-got.Ready != mineTurnSeconds || m.X != target[0] || m.Y != target[1] {
		t.Fatal("teleport did not persist and hand off once")
	}
	w := httptest.NewRecorder()
	other.w = w
	must(t, other.playMine(url.Values{"op": {"poll"}, "slots": {"10"}, "id": {v.ID}, "rev": {n(v.Rev)}}))
	must(t, json.Unmarshal(w.Body.Bytes(), &got))
	if got.Last == nil || got.Last.Weapon != miniere.Teleport || got.Last.TargetY != m.Y {
		t.Fatal("missing teleport replay for a current client")
	}
}

func TestMiniereTeleportPrediction(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no JavaScript runtime")
	}
	var cases []any
	for seed := range 12 {
		b := miniere.New(uint32(seed), true)
		if seed%2 == 1 {
			b.Play(miniere.Move{X: b.Miners[b.Active].X, Power: 100, Angle: -90})
			b.Played = miniere.SuddenDeath
		}
		var valid []miniere.Point
		for x, col := range b.Rock {
			for j := 0; j < len(col); j += 2 {
				if b.CanTeleport(x, col[j]) {
					valid = append(valid, miniere.Point{x, col[j]})
				}
			}
		}
		cases = append(cases, []any{b, valid})
	}
	data, err := json.Marshal(cases)
	must(t, err)
	const test = `
import fs from 'node:fs';
import assert from 'node:assert/strict';
const src=fs.readFileSync('web/miniere-art.js').toString('base64');
const {landingAt}=await import('data:text/javascript;base64,'+src);
for(const [b,expected] of JSON.parse(fs.readFileSync(0,'utf8'))){
  const found=[];
  for(let x=0;x<b.Rock.length;x++){
    const col=b.Rock[x]||[];
    for(let i=0;i<col.length;i+=2){
      const y=landingAt(b,x,col[i],!!b.Played);
      if(y)found.push([x,y]);
    }
  }
  assert.deepEqual(found,expected);
}`
	cmd := exec.Command(node, "--input-type=module", "-e", test)
	cmd.Stdin = bytes.NewReader(data)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestMiniereFuse(t *testing.T) {
	f := url.Values{"x": {"110"}, "angle": {"45"}, "power": {"50"}, "target": {"0"}, "weapon": {"4"}}
	for _, s := range []string{"", "0", "4", "1.5", "bad"} {
		f.Set("fuse", s)
		if _, err := mineMove(f); err == nil {
			t.Fatalf("invalid fuse %q", s)
		}
	}
	f.Set("fuse", "3")
	if m, err := mineMove(f); err != nil || m.Fuse != 3 {
		t.Fatalf("move %+v: %v", m, err)
	}
}

func TestMiniereControls(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no JavaScript runtime")
	}
	const test = `
import fs from 'node:fs';
import assert from 'node:assert/strict';
const src=fs.readFileSync('web/miniere-art.js').toString('base64');
const {Camera,shotPower,health,graveY,stickOffset}=await import('data:text/javascript;base64,'+src);
// A thumb landing off centre can turn straight into a walk, then aim
// again, without lifting or passing through the middle.
const grip={};
for(const [dx,dy,x,y] of [[1,-13,0,-13],[31,-13,31,0],[22,-23,22,0],
                         [-33,-13,-33,0],[-8,-33,0,-33],[-23,-22,0,-22],
                         [3,34,0,34],[32,9,32,0],[0,0,0,0]]){
  const offset=stickOffset(dx,dy,grip);
  assert.deepEqual(offset,[x,y]);
  [grip.x,grip.y]=offset.map(Math.sign);
}
const cam=new Camera();
for(const [x,y] of [[0,0],[113,70],[480,240]]){
  cam.scale(1);
  cam.scale(3,x,y);
  const [u,v]=cam.point(x,y);
  assert(Math.abs(u-x)<1e-8 && Math.abs(v-y)<1e-8);
}
cam.scale(9);
assert.equal(cam.zoom,4);
cam.pan(2000,2000);
assert.deepEqual(cam.point(0,0),[0,0]);
cam.pan(-2000,-2000);
assert.deepEqual(cam.point(480,240),[480,240]);
cam.center(250,110);
assert.deepEqual(cam.point(240,120),[250,110]);
cam.scale(0);
assert.deepEqual([cam.zoom,cam.left,cam.top],[1,0,0]);
// A landscape drag can pull any corner into the middle of the screen
// without changing zoom, even at Fit. Returning to Fit clears the offset.
for(const z of [1,1.3,2,4])for(const x of [0,480])for(const y of [0,240]){
  const c=new Camera();
  c.scale(z);
  c.pan(x?-2000:2000,y?-2000:2000,true);
  const sx=(x-c.left)*z,sy=(y-c.top)*z;
  assert(sx>=144&&sx<=336&&sy>=64&&sy<=176);
  assert(c.outside&&!c.fitted);
  const [u,v]=c.point(sx,sy);
  assert(Math.abs(u-x)+Math.abs(v-y)<1e-8);
  const before=c.left;
  c.glide(240,120,1,16);
  assert(Math.abs(before-c.left)<20);
  c.scale(1);
  assert(c.fitted&&!c.outside);
}
// Simulate one finger moving before the other at a zoom limit. The final
// midpoint should still have its original terrain coordinate underneath it.
for(const z of [1,4]){
  const c=new Camera();
  c.scale(z);
  const anchor=c.point(240,120);
  c.scale(z===1 ? 0.7 : 5,255,120,true,anchor);
  c.scale(z,270,120,true,anchor);
  assert.deepEqual(c.point(270,120),anchor);
}
// A half-second handoff has the same timing on a phone and a desktop.
const fast=new Camera();
for(let i=0;i<6;i++)cam.glide(470,225,2,1000/30);
for(let i=0;i<12;i++)fast.glide(470,225,2,1000/60);
for(const key of ['zoom','left','top'])assert(Math.abs(cam[key]-fast[key])<1e-8);
assert(cam.zoom>1.5&&cam.zoom<2);
for(let i=0;i<30;i++)cam.glide(470,225,2,1000/60);
assert.deepEqual([cam.zoom,cam.left,cam.top,cam.moving],[2,240,120,false]);
cam.glide(25,10,2,16);
cam.pan(10,10);
assert(!cam.moving);
const fresh=new Camera();
fresh.scale(cam.zoom);fresh.place(cam.left,cam.top);
for(const c of [cam,fresh])c.glide(240,120,1,16);
assert.deepEqual(cam,fresh);
// At either end of the map, frame the shooter and their last rival.
// Check the return of a high lob on displays with fractional frame times.
for(const ms of [8,1000/60,33.4,50]){
  const c=new Camera();
  const visible=(x,y)=>x>=c.left&&x<=c.left+480/c.zoom&&y>=c.top&&y<=c.top+240/c.zoom;
  for(const dir of [-1,1]){
    const x=dir<0?470:10,target=480-x;
    const board={Active:0,Miners:[{X:x,Y:30,HP:100},{},{},{},{X:target,Y:202,HP:50}]};
    // At handoff the new miner is prominent, then the rival comes back
    // into view. Neither phase should clip the miner's name or feet.
    for(let t=0;t<720;t+=ms)c.aim(board,x,30,dir,ms,true);
    assert(c.zoom>2&&visible(x,30)&&visible(x,10));
    for(let t=0;t<1000;t+=ms)c.aim(board,x,30,dir,ms);
    assert(visible(x,30)&&visible(target,202));
    const Path=Array.from({length:91},(_,i)=>[x+3*i*dir,30-4*i+.05*i*i]);
    const lob={Frames:91,Flights:[{At:0,Path}],Tracks:[],Impacts:[]};
    for(let f=0;f<90;f+=ms*.06){
      c.action(lob,f,null,ms);
      const [u,v]=Path[Math.round(f)];
      assert(v<0||visible(u,v));
    }
  }
}
// Track a fast crossing shot and pull out to cover the split volley.
const path=Array.from({length:80},(_,i)=>[450-5*i,180-i]);
const shot={Frames:80,Flights:[{At:0,Path:path}],Tracks:[null]};
for(let i=0;i<80;i++){
  cam.action(shot,i,null,1000/60);
  const [x,y]=path[i];
  assert(x>=cam.left&&x<=cam.left+480/cam.zoom);
  assert(y>=cam.top&&y<=cam.top+240/cam.zoom);
}
assert(Math.abs(cam.zoom-1.35)<.01&&cam.left<5);
shot.Flights.push({At:40,Path:[[465,205]]});
cam.action(shot,40,null,800);
assert(cam.left<250&&cam.point(480,240)[0]>=465);
shot.Tally=[{Miner:0},{Miner:1}];
const after={Miners:[{X:18,Y:45,HP:21},{X:460,Y:212,HP:17}]};
cam.action(shot,80,after,100);
assert(cam.zoom>1);
cam.action(shot,92,after,850);
assert.deepEqual([cam.zoom,cam.left,cam.top],[1,0,0]);
// Keep a three-second bank shot and both buried charges in one frame,
// even with a long render followed by two short frames.
const arc=Array.from({length:181},(_,i)=>[60+i*1.6,176-80*Math.abs(Math.sin(i/30))]);
const timed={Frames:217,Fuse:3,Flights:[{At:0,Path:arc}],Tracks:[],
  Impacts:[{Effect:'fuse',At:180,X:348,Y:160,R:0},{Effect:'blast',At:198,X:348,Y:160,R:22},
    {Effect:'fuse',At:198,X:368,Y:160,R:0},{Effect:'blast',At:216,X:368,Y:160,R:22}]};
const steady=new Camera();
steady.scale(1.7,30,140);
let locked;
for(let i=0,f=0;f<217;i++){
  const ms=[16,12,17,58,8,9,13][i%7];
  const mid=steady.point(240,120);
  steady.action(timed,f,null,ms);
  const [x,y]=steady.point(240,120);
  assert(Math.hypot(x-mid[0],y-mid[1])<.7*ms);
  if(f>60){
    locked??=[steady.left,steady.top,steady.zoom];
    assert.deepEqual([steady.left,steady.top,steady.zoom],locked);
    assert(steady.left<=60&&steady.point(480,240)[0]>=390);
  }
  f+=ms*.06;
}
assert.deepEqual([-1,0,700,1400,6000].map(shotPower),[10,10,55,100,100]);
const d={At:120,Stop:144};
for(const end of [0,45,99]){
  let hp=100;
  for(let f=0;f<=160;f++){
    const next=health(100,end,d,f);
    assert(next<=hp && next>=end);
    if(f<=120)assert.equal(next,100);
    if(f<144)assert(next>end);
    else assert.equal(next,end);
    hp=next;
  }
}
const b={Rock:[[30,44,100,160]],Lava:180};
assert.equal(graveY(b,{X:0,Y:45}),100);
assert.equal(graveY(b,{X:0,Y:172}),180);
`
	cmd := exec.Command(node, "--input-type=module", "-e", test)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %.800s", err, out)
	}
}

func TestMiniereRopeChainPrediction(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no JavaScript runtime")
	}
	var cases []any
	for seed := range 12 {
		b := miniere.New(uint32(seed), true)
		for _, angle := range []int{30, 45, 70, 90, 106, 130, 140, 150} {
			r := float64(angle) * math.Pi / 180
			dx, dy := int(math.Floor(math.Cos(r)*1024+.5)), -int(math.Floor(math.Sin(r)*1024+.5))
			keys := strings.Repeat("1", 20) + "999" + strings.Repeat("1", 20) + "999" + strings.Repeat("4", 10)
			for _, second := range []int{angle, angle + 5, angle - 5} {
				a := float64(second) * math.Pi / 180
				d := miniere.Point{int(math.Floor(math.Cos(a)*1024 + .5)), -int(math.Floor(math.Sin(a)*1024 + .5))}
				casts := []miniere.Point{d, {dx, dy}}
				board := b
				if shot, ok := board.SwingChain(b.Miners[b.Active].X, dx, dy, keys, casts); ok {
					cases = append(cases, []any{b, angle, keys, shot, []int{second, angle}})
				}
			}
		}
	}
	if len(cases) < 2 {
		t.Fatal("too few valid chains")
	}
	data, err := json.Marshal(cases)
	must(t, err)
	const test = `
import fs from 'node:fs';
import assert from 'node:assert/strict';
const src=fs.readFileSync('web/miniere-rope.js').toString('base64');
const {Swing,hook}=await import('data:text/javascript;base64,'+src);
// The lab fixture gives us room to reverse and re-hook without a wall.
const b={Rock:Array.from({length:480},()=>[15,35,185,240]),Miners:[{X:160,Y:185,HP:100}],Active:0,Lava:216};
const r=new Swing(b,160,185,hook(b,160,185,60),60,1);
const firstAnchor=r.hook.anchor;
for(let i=0;i<35;i++)assert.equal(r.step(1,-1),false);
assert.equal(r.angle,60);
while(r.dir===1&&r.tick<200)assert.equal(r.step(-1,0),false);
assert.equal(r.angle,120);
assert.deepEqual(r.hook.anchor,firstAnchor); // Never move the active anchor.
assert.equal(r.toggle(),true);
for(let i=0;i<4;i++)assert.equal(r.step(0,-1),false);
assert.equal(r.angle,120); // Reeling/aim inputs cannot alter the fall angle.
const velocity=[r.vx,r.vy];
assert.equal(r.toggle(),true);
assert.deepEqual(r.casts,[[-512,-887]]);
assert.deepEqual([r.vx,r.vy],velocity);
assert(r.hook.anchor[0]<r.x);
while(r.dir<0&&r.tick<200)assert.equal(r.step(1,-1),false);
assert.equal(r.angle,60);
const vertical=new Swing(b,160,185,hook(b,160,185,90),90,-1);
assert.equal(vertical.angle,90);
assert.equal(vertical.dir,-1);
vertical.vx=0;
assert.equal(vertical.step(0,0),false);
assert.equal(vertical.dir,-1);
assert.equal(vertical.angle,90);
for(const [b,angle,keys,s,angles] of JSON.parse(fs.readFileSync(0,'utf8'))){
  const {X,Y}=b.Miners[b.Active], h=hook(b,X,Y,angle);
  const ride=new Swing(b,X,Y,h);
  for(let i=0;i<s.Landing;i++){
    const on=i<keys.length&&keys[i]!=='9';
    if(ride.attached!==on){
      const before=[ride.vx,ride.vy,ride.fx,ride.fy];
      assert.equal(ride.toggle(on?angles[ride.casts.length]:angle),true);
      assert.deepEqual([ride.vx,ride.vy,ride.fx,ride.fy],before);
      if(on)assert.deepEqual(ride.hook.anchor,s.Rope.Spans[ride.casts.length].Anchor);
    }
    const k=on?+keys[i]:4;
    const done=ride.step(k%3-1,Math.floor(k/3)-1);
    assert.deepEqual([ride.x,ride.y],s.Route[i]);
    assert.equal(done,i===s.Landing-1);
  }
  assert.equal(ride.keys,keys);
  assert.equal(ride.casts.length,2);
}`
	cmd := exec.Command(node, "--input-type=module", "-e", test)
	cmd.Stdin = bytes.NewReader(data)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}
