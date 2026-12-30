package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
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
	v := requestMineSeat(t, q, n, false)
	if v.Status != "waiting" || v.Size != n {
		t.Fatalf("queue %d: %s (%d)", n, v.Status, v.Size)
	}
	return v
}

func requestMineSeat(t *testing.T, q *request, n int, existing bool) mineView {
	t.Helper()
	q.r.URL.Path = "/miniere"
	w := httptest.NewRecorder()
	q.w = w
	f := url.Values{"op": {"join"}, "size": {strconv.Itoa(n)}, "ticket": {q.issue("miniere", q.CSRF, q.Now)}}
	if existing {
		f.Set("existing", "1")
	}
	must(t, q.playMine(f))
	var v mineView
	must(t, json.Unmarshal(w.Body.Bytes(), &v))
	return v
}

func TestMiniereJoinListedGame(t *testing.T) {
	a, b := minePlayers(t)
	for i, n := range []int{2, 4, 8} {
		// Prime the shared counts and perform all three operations in one second.
		a.mineCounts(a.Now)
		id := joinSize(t, a, n).ID
		if got := a.mineCounts(a.Now); got[i] != 1 {
			t.Fatalf("new game missing from lobby: %v", got)
		}
		if got := mineAction(t, a, "cancel", id).Queues; got[i] != 0 {
			t.Fatalf("cancel returned the player's own empty game: %v", got)
		}
		stale := requestMineSeat(t, b, n, true)
		if stale.Status != "lobby" || stale.Ticket == "" || mineAction(t, b, "poll", "").Status != "lobby" {
			t.Fatalf("stale %d-player listing created a waiting game", n)
		}
		id = joinSize(t, a, n).ID
		v := requestMineSeat(t, b, n, true)
		if v.Status != "waiting" || v.ID != id || len(v.Players) != 2 || v.Size != n {
			t.Fatalf("failed to join listed %d-player game", n)
		}
		mineAction(t, b, "cancel", id)
		mineAction(t, a, "cancel", id)
		balance(t, a.store, a.User.Name, 4096)
		balance(t, b.store, b.User.Name, 4096)
	}
}

func TestMiniereLastSeat(t *testing.T) {
	for _, n := range []int{2, 4, 8} {
		ps := mineAccounts(t, n+1)
		id := joinSize(t, ps[0], n).ID
		for _, p := range ps[1 : n-1] {
			requestMineSeat(t, p, n, true)
		}
		// Two lobby visitors both saw the last seat. Redis must only
		// admit one, even if the second request arrives before confirmation.
		last := requestMineSeat(t, ps[n-1], n, true)
		if !last.Paired || last.ID != id || len(last.Players) != n {
			t.Fatalf("last seat did not fill the %d-player game", n)
		}
		if v := requestMineSeat(t, ps[n], n, true); v.Status != "lobby" {
			t.Fatal("late Join opened a new game")
		}
		for _, p := range ps[:n] {
			mineAction(t, p, "ready", id)
		}
		for _, p := range ps[:n] {
			if v := mineAction(t, p, "ready", id); v.Status != "play" || v.ID != id {
				t.Fatal("repeated confirmation did not resume the same match")
			}
			balance(t, p.store, p.User.Name, 4096-minePrice)
		}
		balance(t, ps[n].store, ps[n].User.Name, 4096)
	}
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

func TestMiniereWaitingBalance(t *testing.T) {
	for _, n := range []int{2, 4, 8} {
		a, b := minePlayers(t)
		id := joinSize(t, a, n).ID
		// The first player spends elsewhere before anyone else joins.
		_, err := a.do("HSET", a.prefix+"u:"+a.User.Name, "balance", 4)
		must(t, err)
		if got := requestMineSeat(t, b, n, true); got.Status != "lobby" {
			t.Errorf("admitted a player to an unpayable %d-player game", n)
		}
		if v := mineAction(t, a, "poll", id); v.Status != "lobby" {
			t.Errorf("kept an unpayable %d-player game open", n)
		}
		balance(t, b.store, b.User.Name, 4096)
	}

	ps := mineAccounts(t, 3)
	id := joinSize(t, ps[0], 4).ID
	joinSize(t, ps[1], 4)
	_, err := ps[0].do("HSET", ps[0].prefix+"u:player0", "balance", 4)
	must(t, err)
	if got := ps[2].mineCounts(ps[2].Now); got[1] != 1 {
		t.Fatalf("wrong number of playable seats: %v", got)
	}
	v := requestMineSeat(t, ps[2], 4, true)
	if v.ID != id || !slices.Equal(v.Players, []string{"player1", "player2"}) {
		t.Fatal("an unaffordable seat displaced other players")
	}
}

func mineTeam(t *testing.T, n int) (mineView, []*request) {
	t.Helper()
	ps := mineAccounts(t, n)
	return startMineTeam(t, ps)
}

func startMineTeam(t *testing.T, ps []*request) (mineView, []*request) {
	t.Helper()
	n := len(ps)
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

func TestMiniereTeamPortraits(t *testing.T) {
	for _, n := range []int{4, 8} {
		ps := mineAccounts(t, n)
		custom := defaultAvatar("custom")
		_, err := ps[0].do("HSET", ps[0].prefix+"u:"+ps[0].User.Name, "avatar", custom)
		must(t, err)
		var id string
		for _, p := range ps {
			id = joinSize(t, p, n).ID
		}
		for _, p := range ps[:n-1] {
			if len(mineAction(t, p, "ready", id).Avatars) != 0 {
				t.Fatal("assigned portraits before team selection")
			}
		}
		start := mineAction(t, ps[n-1], "ready", id)
		for _, v := range []mineView{start, mineAction(t, ps[0], "poll", "")} {
			if len(v.Avatars) != n || !slices.Equal(v.Players, start.Players) {
				t.Fatal("missing portraits or shuffled again on reconnect")
			}
			for i, name := range v.Players {
				var art string
				if name == ps[0].User.Name {
					art = custom
				}
				if v.Avatars[i] != avatar(name, art) {
					t.Fatalf("wrong portrait at seat %d", i)
				}
			}
		}
		if len(mineAction(t, ps[0], "poll", id).Avatars) != 0 {
			t.Fatal("sent portraits again on a board update")
		}
	}
}

func TestMiniereTeamRotation(t *testing.T) {
	for _, n := range []int{4, 8} {
		v, ps := mineTeam(t, n)
		id := v.ID
		first := v.Actor
		for i := range 2 * n {
			want := ((i % 2) ^ first) + 2*((i%n)/2)
			if v.Actor != want {
				t.Fatalf("turn %d actor %d, want %d", i, v.Actor, want)
			}
			for _, p := range ps {
				p.Now = v.Deadline - 1
				mineAction(t, p, "poll", id)
			}
			ps[0].Now = v.Deadline
			v = mineAction(t, ps[0], "poll", id)
			if v.Out != 0 || v.Board.Reason != "" {
				t.Fatal("missed turn cost a player their seat")
			}
		}
		observer := ps[1-first]
		observer.Now = v.Ready
		ps[first].Now = v.Ready
		mineAction(t, ps[first], "leave", id)
		v = mineAction(t, observer, "poll", id)
		if v.Out != 1<<first || v.Board.Reason != "" || v.Actor != 1-first {
			t.Fatal("leaving ended match or failed to pass turn")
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

func TestMiniereTeamHandoff(t *testing.T) {
	for _, n := range []int{4, 8} {
		v, ps := mineTeam(t, n)
		first := v.Actor
		absent := 1 - first
		cover := absent + 2
		for i := 1; i <= 2*n+1; i++ {
			for j, p := range ps {
				if j == absent {
					continue
				}
				p.Now = v.Deadline - 1
				mineAction(t, p, "poll", v.ID)
			}
			ps[first].Now = v.Deadline
			v = mineAction(t, ps[first], "poll", v.ID)
			want := ((i % 2) ^ first) + 2*((i%n)/2)
			if want == absent {
				want = cover
				if v.Relay != cover+1 || v.Deadline != ps[first].Now+mineTurnSeconds {
					t.Fatal("substitute did not receive a full turn")
				}
				chatPage(t, ps[cover], v.ID, 0, "", "paused")
			} else if v.Relay != 0 {
				t.Fatal("covering a turn changed the scheduled rotation")
			}
			if v.Actor != want || v.Board.Reason != "" || v.Board.Turn != i {
				t.Fatalf("%d seats turn %d: actor %d want %d", n, i, v.Actor, want)
			}
			if (v.Out != 0) != (i == 2*n+1) {
				t.Fatalf("forfeit timing on turn %d", i)
			}
		}
		if v.Out != 1<<absent || mineAction(t, ps[absent], "poll", v.ID).Status != "lobby" {
			t.Fatal("only the disconnected player should lose a seat")
		}
	}
}

func TestMiniereNoMidTurnSwitch(t *testing.T) {
	v, ps := mineTeam(t, 4)
	first := v.Actor
	next := 1 - first
	cover := next + 2
	ps[cover].Now = v.Deadline - 1
	mineAction(t, ps[cover], "poll", v.ID)
	ps[first].Now = v.Deadline
	v = mineAction(t, ps[first], "poll", v.ID)
	if v.Actor != cover {
		t.Fatal("offline player was assigned a new turn")
	}
	ps[next].Now = v.Ready + 1
	if back := mineAction(t, ps[next], "poll", ""); back.Actor != cover || back.Rev != v.Rev {
		t.Fatal("rejoining took the turn away from the substitute")
	}
	ps[next].Now = v.Deadline - 1
	if mid := mineAction(t, ps[next], "poll", v.ID); mid.Actor != cover || mid.Rev != v.Rev {
		t.Fatal("silence during a turn must not transfer control")
	}
	ps[next].Now = v.Deadline
	v = mineAction(t, ps[next], "poll", v.ID)
	if v.Actor != first+2 || v.Relay != 0 || v.Board.Turn != 2 {
		t.Fatal("without a connected teammate, keep the scheduled player")
	}
}

func TestMiniereRelease(t *testing.T) {
	v, players := mineTeam(t, 4)
	viewer := players[1-v.Actor]
	// Listen through a real HTTP connection so a blocked Pub/Sub read
	// would hold Shutdown open for the entire ten-second watch.
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	viewer.watchCtx = ctx
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := *viewer
		q.w, q.r = w, r
		if err := q.mineLive(url.Values{"id": {v.ID}}, true); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	client := &http.Client{Timeout: 4 * time.Second}
	res, err := client.Get(server.URL)
	must(t, err)
	defer res.Body.Close()
	dec := json.NewDecoder(res.Body)
	var hello []int
	must(t, dec.Decode(&hello))
	if !slices.Equal(hello, []int{v.Rev}) {
		t.Fatalf("unexpected hello %v", hello)
	}
	stop()
	deadline, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	must(t, server.Config.Shutdown(deadline))
	if err := dec.Decode(&hello); err != io.EOF {
		t.Fatalf("expected clean end of stream, got %v", err)
	}

	// A fresh web process reads the same room and picks up chat sent in
	// the gap. A reconnect uses the existing seat, never another buy-in.
	chatPage(t, viewer, v.ID, 0, "still here", "ok")
	after := authorRequest(t, viewer.store, viewer.User.Name, viewer.Now)
	got := mineAction(t, after, "poll", v.ID)
	if got.Status != "play" || got.ID != v.ID || got.Rev != v.Rev || got.Deadline != v.Deadline ||
		got.Actor != v.Actor || got.Seat != 1-v.Actor || got.ChatSeq != 1 || got.Balance != 4091 {
		t.Fatal("restart changed the game or lost the chat cursor")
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
	sender := *viewer
	chatPage(t, &sender, v.ID, 0, "hello", "ok")
	read(0, 1) // Only the cursor travels over the shared motion channel.
	// A stale pose and a message on an unrelated channel are invisible.
	must(t, actor.mineLive(url.Values{"id": {v.ID}, "rev": {"1"}, "pose": {pose}}, false))
	c := actor.primary.Get()
	must(t, actor.minePublish(c, "another-game", []int{99}))
	c.Close()
	must(t, actor.mineLive(form, false))
	read(0, v.Actor, x, 50, 0, 200, 75, 0, 0, 0, 0, 0)
	for _, w := range []int{3, 7} {
		p := fmt.Sprintf("%d,50,%d,-1,0,0,-1,0,0,0", x, w)
		view := mineAction(t, actor, "poll", v.ID)
		if _, ok := view.frame(p); ok {
			t.Fatal("locked air strike relayed")
		}
		view.Board.Turn = 6
		if _, ok := view.frame(p); !ok {
			t.Fatal("unset air strike could not be relayed")
		}
	}
	snapshot := mineAction(t, actor, "poll", v.ID)
	if snapshot.Rev != 0 || snapshot.Board.Turn != 0 {
		t.Fatal("cosmetic update changed game")
	}
	actor.Now = v.Deadline
	late := *actor
	w := httptest.NewRecorder()
	late.w = w
	must(t, late.mineLive(form, false))
	if w.Code != http.StatusNoContent {
		t.Fatal("late movement should be discarded")
	}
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
