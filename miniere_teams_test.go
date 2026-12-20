package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"testing"
	"time"
)

func mineAccounts(t *testing.T, n int) []*request {
	t.Helper()
	s := testStore(t)
	now := time.Now().Unix()
	var players []*request
	for i := range n {
		name := fmt.Sprintf("player%d", i)
		founder(t, s, name)
		q := authorRequest(t, s, name, now)
		q.CSRF = token()
		players = append(players, q)
	}
	return players
}

func joinSize(t *testing.T, q *request, n int) mineView {
	t.Helper()
	q.r.URL.Path = "/miniere"
	w := httptest.NewRecorder()
	q.w = w
	must(t, q.playMine(url.Values{"op": {"join"}, "size": {strconv.Itoa(n)}, "ticket": {q.issue("miniere", q.CSRF, q.Now)}}))
	var v mineView
	must(t, json.Unmarshal(w.Body.Bytes(), &v))
	if v.Status != "waiting" || v.Size != n {
		t.Fatalf("queue %d: %s (%d)", n, v.Status, v.Size)
	}
	return v
}

func TestMiniereQueues(t *testing.T) {
	ps := mineAccounts(t, 6)
	a, b, c, d := ps[0], ps[1], ps[2], ps[3]
	qcheck := func(counts ...int) {
		w := httptest.NewRecorder()
		a.mineOccupancy(w, a.Now)
		a.Now++
		var got []int
		must(t, json.Unmarshal(w.Body.Bytes(), &got))
		if !slices.Equal(counts, got) {
			t.Fatalf("queues %v, want %v", got, counts)
		}
	}
	qcheck(0, 0, 0)
	id := joinSize(t, a, 4).ID
	joinSize(t, b, 4)
	joinSize(t, c, 8)
	joinSize(t, d, 2)
	qcheck(1, 2, 1)
	mineAction(t, b, "cancel", id)
	qcheck(1, 1, 1)
	joinSize(t, b, 4)
	// A single player's heartbeat expires while a teammate keeps polling.
	_, err := a.do("DEL", a.prefix+"miniere:1:seat:"+a.User.Name)
	must(t, err)
	qcheck(1, 1, 1)
	if v := joinSize(t, a, 4); len(v.Players) != 2 || v.ID != id {
		t.Fatal("expired seat duplicated")
	}
	joinSize(t, ps[4], 4)
	joinSize(t, ps[5], 4)
	qcheck(1, 0, 1)
	for _, p := range []*request{a, b, ps[4]} {
		if mineAction(t, p, "ready", id).Status != "waiting" {
			t.Fatal("started before all confirmations")
		}
	}
	mineAction(t, ps[5], "cancel", id)
	for _, p := range []*request{a, b, ps[4], ps[5]} {
		if mineAction(t, p, "poll", id).Status != "lobby" {
			t.Fatal("late cancel ignored")
		}
		balance(t, p.store, p.User.Name, 4096)
	}
}

func TestMiniereInsufficientTeamBalance(t *testing.T) {
	ps := mineAccounts(t, 4)
	var id string
	for _, p := range ps {
		id = joinSize(t, p, 4).ID
	}
	for _, p := range ps[:3] {
		mineAction(t, p, "ready", id)
	}
	_, err := ps[0].do("HSET", ps[0].prefix+"u:player0", "balance", 4)
	must(t, err)
	_, err = ps[3].mineState("ready", id, nil, 0)
	refused(t, err)
	for _, p := range ps[1:] {
		balance(t, p.store, p.User.Name, 4096)
		if mineAction(t, p, "poll", id).Status != "lobby" {
			t.Fatal("unpayable room not cancelled")
		}
	}
}

func mineTeam(t *testing.T, n int) (mineView, []*request) {
	t.Helper()
	ps := mineAccounts(t, n)
	var id string
	for _, p := range ps {
		id = joinSize(t, p, n).ID
	}
	for _, p := range ps {
		mineAction(t, p, "ready", id)
	}
	seats := make([]*request, n)
	var v mineView
	for _, p := range ps {
		v = mineAction(t, p, "poll", id)
		if v.Status != "play" || v.Size != n || v.Players[v.Seat] != p.User.Name || v.You != v.Seat%2 || seats[v.Seat] != nil {
			t.Fatal("invalid seating")
		}
		seats[v.Seat] = p
		balance(t, p.store, p.User.Name, 4091)
	}
	return v, seats
}

func TestMiniereTeamRotation(t *testing.T) {
	for _, n := range []int{4, 8} {
		v, ps := mineTeam(t, n)
		id := v.ID
		first := v.Actor
		for i := range n {
			want := (i % 2) ^ first + 2*(i/2)
			if v.Actor != want {
				t.Fatalf("turn %d actor %d, want %d", i, v.Actor, want)
			}
			ps[0].Now = v.Deadline
			v = mineAction(t, ps[0], "poll", id)
			if v.Misses[want] != 1 || v.Out != 0 {
				t.Fatal("first miss cost a player their seat")
			}
		}
		observer := ps[1-first]
		observer.Now = v.Deadline
		v = mineAction(t, observer, "poll", id)
		if v.Out != 1<<first || v.Board.Reason != "" || v.Actor != 1-first {
			t.Fatal("personal timeout ended match or failed to pass turn")
		}
		newID := joinSize(t, ps[first], 2).ID
		// Other side leaves. No one can overwrite the departed player's next
		// match, pay that player or trigger a second settlement.
		for i := 1 - first; i < n; i += 2 {
			ps[i].Now = observer.Now
			v = mineAction(t, ps[i], "leave", id)
		}
		if v.Board.Reason != "Forfeit" || v.Board.Winner != first {
			t.Fatal("team forfeit failed")
		}
		winner := ps[first+2]
		_, err := winner.mineState("save", id, v.mineRound, v.Rev)
		must(t, err)
		if w := mineAction(t, ps[first], "poll", newID); w.Status != "waiting" || w.ID != newID {
			t.Fatal("new seat overwritten")
		}
		for i, p := range ps {
			amount := int64(4091)
			if i%2 == first && i != first {
				amount += 8
			}
			balance(t, p.store, p.User.Name, amount)
		}
	}
}

func TestMiniereLive(t *testing.T) {
	v, ps := mineTeam(t, 4)
	actor, viewer := ps[v.Actor], ps[v.Actor+2]
	x := v.Board.Miners[v.Board.Active].X
	pose := fmt.Sprintf("%d,50,0,200,75,0,0,0,0,0", x)
	form := url.Values{"id": {v.ID}, "rev": {"0"}, "pose": {pose}}
	refused(t, viewer.mineLive(form, false))
	outsider := *viewer
	outsider.User = nil
	refused(t, outsider.mineLive(form, true))
	for _, badPose := range []string{"-1,15,0,200,75,0,0,0,0,0", pose + "\n", pose + ",0", "0,0,9,0,0,1,0,0,0,0"} {
		refused(t, actor.mineLive(url.Values{"id": {v.ID}, "rev": {"0"}, "pose": {badPose}}, false))
	}
	done := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := *viewer
		q.w, q.r = w, r
		done <- q.mineLive(url.Values{"id": {v.ID}}, true)
	}))
	defer server.Close()
	client := &http.Client{Timeout: 4 * time.Second}
	res, err := client.Get(server.URL)
	must(t, err)
	defer res.Body.Close()
	dec := json.NewDecoder(res.Body)
	read := func(want ...int) {
		var frame []int
		must(t, dec.Decode(&frame))
		if !slices.Equal(frame, want) {
			t.Fatalf("got frame %v, want %v", frame, want)
		}
	}
	read(0)
	// A stale pose and a message on an unrelated channel are invisible.
	must(t, actor.mineLive(url.Values{"id": {v.ID}, "rev": {"1"}, "pose": {pose}}, false))
	c := actor.primary.Get()
	must(t, actor.minePublish(c, "another-game", []int{99}))
	c.Close()
	must(t, actor.mineLive(form, false))
	read(0, v.Actor, x, 50, 0, 200, 75, 0, 0, 0, 0, 0)
	snapshot := mineAction(t, actor, "poll", v.ID)
	if snapshot.Rev != 0 || snapshot.Board.Turn != 0 {
		t.Fatal("cosmetic update changed game")
	}
	actor.Now = v.Deadline
	mineAction(t, actor, "poll", v.ID)
	read(1)
	res.Body.Close()
	select {
	case err := <-done:
		must(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("watch outlived disconnected browser")
	}
}
