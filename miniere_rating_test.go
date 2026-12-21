package main

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func onlyMineMatch(t *testing.T, q *request) map[string]string {
	t.Helper()
	key := q.prefix + "miniere:1:matches"
	rows, err := redis.Values(q.do("XRANGE", key, "-", "+"))
	must(t, err)
	if len(rows) != 1 {
		t.Fatalf("got %d matches, want one", len(rows))
	}
	entry := rows[0].([]any)
	fields, err := redis.StringMap(entry[1], nil)
	must(t, err)
	// The automatic ID must be queryable by end time alone.
	ms := strings.Split(string(entry[0].([]byte)), "-")[0]
	rows, err = redis.Values(q.do("XRANGE", key, ms, ms))
	must(t, err)
	if len(rows) != 1 {
		t.Fatal("missing match by date")
	}
	return fields
}

func TestMiniereTeamElo(t *testing.T) {
	for _, n := range []int{4, 8} {
		v, ps := mineTeam(t, n)
		// Gold loses one seat. The leaver plays elsewhere before settlement.
		mineAction(t, ps[0], "leave", v.ID)
		a := ps[2]
		key := a.prefix + "miniere:1:elo"
		_, err := a.do("ZADD", key, 1230, v.Players[0])
		must(t, err)
		v = mineAction(t, a, "poll", v.ID)
		v.Board.Winner, v.Board.Reason = 0, "Knockout"
		_, err = a.mineState("save", v.ID, v.mineRound, v.Rev)
		must(t, err)
		for i, name := range v.Players {
			want, field := 1184, "mine_l"
			if i == 0 {
				want = 1214
			} else if i%2 == 0 {
				want, field = 1216, "mine_w"
			}
			score, err := redis.Int(a.do("ZSCORE", key, name))
			must(t, err)
			games, err := redis.Int(a.do("HGET", a.prefix+"u:"+name, field))
			must(t, err)
			if score != want || games != 1 {
				t.Fatalf("seat %d: rating %d, games %d", i, score, games)
			}
		}
		row := onlyMineMatch(t, a)
		if row["out"] != "1" || len(strings.Split(row["seats"], ",")) != n {
			t.Fatal(row)
		}
	}
}

func TestMiniereRatingFailure(t *testing.T) {
	a, b := minePlayers(t)
	id := mineAction(t, a, "join", "").ID
	mineAction(t, b, "join", "")
	v := mineAction(t, a, "ready", id)
	badKey := a.prefix + "miniere:1:matches"
	_, err := a.do("SET", badKey, "wrong type")
	must(t, err)
	v.Board.Winner, v.Board.Reason = 1, "Forfeit"
	if _, err = a.mineState("save", id, v.mineRound, v.Rev); err == nil {
		t.Fatal("expected stream write failure")
	}
	balance(t, a.store, "talpa", 4091)
	if retry := mineAction(t, a, "poll", id); retry.Rev != v.Rev || retry.Board.Reason != "" {
		t.Fatal("partial result committed")
	}
	_, err = a.do("DEL", badKey)
	must(t, err)
	end, err := a.mineState("save", id, v.mineRound, v.Rev)
	must(t, err)
	if end.Elo == nil || end.Elo.Rating != 1184 {
		t.Fatal("failed match counted twice")
	}
	balance(t, a.store, "talpa", 4099)
	onlyMineMatch(t, a)
}

func TestMiniereUnderdogs(t *testing.T) {
	ps := mineAccounts(t, 4)
	key := ps[0].prefix + "miniere:1:elo"
	// Whichever crew gets the 2,000-rated player has a 400-point advantage.
	_, err := ps[0].do("ZADD", key, 2000, ps[0].User.Name)
	must(t, err)
	v, seats := startMineTeam(t, ps)
	favorite := 0
	for i, q := range seats {
		if q == ps[0] {
			favorite = i % 2
		}
	}
	v.Board.Winner, v.Board.Reason = 1-favorite, "Knockout"
	_, err = ps[0].mineState("save", v.ID, v.mineRound, v.Rev)
	must(t, err)
	for i, q := range seats {
		end := mineAction(t, q, "poll", v.ID)
		want := 29
		if i%2 == favorite {
			want = -29
		}
		if end.Elo == nil || end.Elo.Delta != want {
			t.Fatalf("seat %d: rating %+v, want delta %d", i, end.Elo, want)
		}
	}
}

func TestMiniereRanking(t *testing.T) {
	a, b := minePlayers(t)
	key := a.prefix + "miniere:1:elo"
	for i := range 50 {
		_, err := a.do("ZADD", key, 1300+i, fmt.Sprintf("miner%d", i))
		must(t, err)
	}
	id := mineAction(t, a, "join", "").ID
	mineAction(t, b, "join", "")
	mineAction(t, a, "ready", id)
	mineAction(t, a, "leave", id)
	page := func(q *request) string {
		w := httptest.NewRecorder()
		q.w = w
		must(t, q.mineLeaderboard())
		return w.Body.String()
	}
	if html := page(a); !strings.Contains(html, "/u/orso") || !strings.Contains(html, "<td>52</td>") || strings.Contains(html, "/u/talpa") || strings.Index(html, "miner49") > strings.Index(html, "miner48") {
		t.Fatal("missing viewer or wrong order")
	}
	guest := *a
	guest.User = nil
	if html := page(&guest); strings.Contains(html, "/u/orso") || strings.Contains(html, "/u/talpa") || strings.Count(html, "/u/") != 50 {
		t.Fatal("guest leaderboard should stop at 50")
	}
	must(t, a.retireAccount(a.User, time.Now().Unix(), ""))
	if _, err := redis.Int(a.do("ZSCORE", key, "orso")); err != redis.ErrNil {
		t.Fatalf("retired player on leaderboard: %v", err)
	}
	onlyMineMatch(t, b)
}
