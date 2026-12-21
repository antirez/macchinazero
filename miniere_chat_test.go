package main

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gomodule/redigo/redis"
	"macchinazero.com/internal/miniere"
)

func chatPage(t *testing.T, q *request, id string, after int, text, status string) mineChatPage {
	t.Helper()
	w := httptest.NewRecorder()
	q.w = w
	f := url.Values{"id": {id}, "after": {num(int64(after))}}
	if text != "" {
		f.Set("text", text)
	}
	must(t, q.mineChat(f))
	var page mineChatPage
	must(t, json.Unmarshal(w.Body.Bytes(), &page))
	if page.Status != status || (status != "ok" && len(page.Lines) > 0) || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected chat response %s (wanted %s)", page.Status, status)
	}
	return page
}

func TestMiniereChatSeats(t *testing.T) {
	v, ps := mineTeam(t, 4)
	actor, next, other := ps[v.Actor], ps[1-v.Actor], ps[v.Actor+2]
	id := v.ID
	chatPage(t, actor, id, 0, "", "paused")
	chatPage(t, actor, id, 0, "hidden", "paused")
	chatPage(t, other, digest("wrong"), 0, "", "closed")
	guest := *other
	guest.User = nil
	refused(t, guest.mineChat(url.Values{"id": {id}, "after": {"0"}}))
	for _, body := range []string{" ", "a\nb", string([]byte{0xff}), strings.Repeat("🍌", 161)} {
		refused(t, other.mineChat(url.Values{"id": {id}, "after": {"0"}, "text": {body}}))
	}
	msg := "Ciao <svg> 🍌"
	page := chatPage(t, other, id, 0, msg, "ok")
	if page.Seq != 1 || len(page.Avatars) != 4 || len(page.Lines) != 1 {
		t.Fatal("missing initial chat")
	}
	var line []any
	must(t, json.Unmarshal(page.Lines[0], &line))
	if line[0] != float64(v.Actor+2) || line[1] != msg {
		t.Fatalf("invalid message %v", line)
	}
	if n := len(chatPage(t, next, id, 1, "", "ok").Lines); n != 0 {
		t.Fatal("repeated message")
	}
	chatPage(t, other, id, 1, strings.Repeat("🍌", 160), "ok")
	chatPage(t, other, id, 2, "three", "ok")
	chatPage(t, other, id, 3, "four", "slow")
	if v2 := mineAction(t, actor, "poll", id); v2.Rev != v.Rev || v2.ChatSeq != 3 || v2.Deadline != v.Deadline {
		t.Fatal("chat changed board")
	}
	// A shot advances the next seat before the old player has finished moving.
	v.Board.Skip()
	v.Last = &miniere.Shot{Shooter: v.Actor * 4}
	v.LastSeat = v.Actor
	v.Ready = actor.Now + 6
	v.Retreat = &mineRetreat{At: actor.Now, Handoff: v.Ready}
	_, err := actor.mineState("save", id, v.mineRound, v.Rev)
	must(t, err)
	chatPage(t, actor, id, 0, "retreat", "paused")
	chatPage(t, next, id, 0, "", "ok")
	actor.Now = v.Ready
	next.Now = v.Ready
	chatPage(t, next, id, 0, "", "paused")
	chatPage(t, actor, id, 0, "", "ok")
	mineAction(t, other, "leave", id)
	chatPage(t, other, id, 0, "", "closed")
	chatPage(t, other, id, 0, "gone", "closed")
}

func TestMiniereChatExpiry(t *testing.T) {
	a, b := minePlayers(t)
	practice := mineAction(t, a, "practice", "")
	chatPage(t, a, practice.ID, 0, "practice", "closed")
	mineAction(t, a, "leave", practice.ID)
	mineAction(t, a, "dismiss", practice.ID)
	id := mineAction(t, a, "join", "").ID
	chatPage(t, a, id, 0, "waiting", "closed")
	mineAction(t, b, "join", "")
	v := mineAction(t, a, "ready", id)
	if v.Status != "play" {
		t.Fatal("duel not ready")
	}
	sender := []*request{b, a}[v.Actor]
	base := a.prefix + "miniere:1:"
	key := base + "chat:" + id
	for i := range 106 {
		sender.Now += 3
		page := chatPage(t, sender, id, i, "test", "ok")
		if page.Seq != i+1 || len(page.Lines) != 1 {
			t.Fatal("incorrect cursor")
		}
	}
	if page := chatPage(t, sender, id, 0, "", "ok"); len(page.Lines) != 100 || page.Seq != 106 {
		t.Fatal("unbounded history")
	}
	if n, err := redis.Int(a.do("LLEN", key)); err != nil || n != 100 {
		t.Fatal("bad chat retention")
	}
	a.Now = sender.Now
	b.Now = a.Now
	v = mineAction(t, a, "leave", id)
	if v.ChatUntil != a.Now+120 {
		t.Fatalf("missing deadline %+v", v.ChatUntil)
	}
	for _, q := range []*request{a, b} {
		q.Now = v.ChatUntil - 1
		chatPage(t, q, id, 106, "gg", "ok")
		if got := mineAction(t, q, "poll", ""); got.ChatUntil != v.ChatUntil {
			t.Fatal("countdown reset")
		}
	}
	roomTTL, err := redis.Int(a.do("TTL", base+"game:"+id))
	must(t, err)
	ttl, err := redis.Int(a.do("TTL", key))
	must(t, err)
	if ttl <= 0 || ttl > roomTTL+1 || ttl < roomTTL-1 {
		t.Fatalf("chat expires %d, room %d", ttl, roomTTL)
	}
	mineAction(t, a, "dismiss", id)
	chatPage(t, a, id, 0, "", "closed")
	b.Now = v.ChatUntil
	chatPage(t, b, id, 0, "", "closed")
	_, err = b.do("DEL", key)
	must(t, err)
	chatPage(t, b, id, 0, "late", "closed")
	if exists, err := redis.Bool(b.do("EXISTS", key)); err != nil || exists {
		t.Fatal("late write recreated chat")
	}
}

func TestMiniereChatUpgrade(t *testing.T) {
	v, ps := mineTeam(t, 4)
	base := ps[0].prefix + "miniere:1:"
	room := base + "game:" + v.ID
	_, err := ps[0].do("HDEL", room, "actor", "previous", "readyAt", "expires")
	must(t, err)
	if old := mineAction(t, ps[0], "poll", v.ID); old.ChatSeq >= 0 {
		t.Fatal("offered chat without a turn check")
	}
	chatPage(t, ps[2], v.ID, 0, "early", "closed")
	ps[0].Now = v.Deadline
	next := mineAction(t, ps[0], "poll", v.ID)
	if next.ChatSeq != 0 || next.Actor == v.Actor {
		t.Fatal("did not enable chat at the first saved turn")
	}
	chatPage(t, ps[next.Actor], v.ID, 0, "", "paused")
	chatPage(t, ps[v.Actor], v.ID, 0, "hello", "ok")
}

func TestMiniereChatAfterResult(t *testing.T) {
	a, b := minePlayers(t)
	id := mineAction(t, a, "join", "").ID
	mineAction(t, b, "join", "")
	mineAction(t, a, "ready", id)
	v := mineAction(t, b, "leave", id)
	// No messages during play. The very first send can be after the result.
	a.Now = v.ChatUntil - 1
	chatPage(t, a, id, 0, "gg", "ok")
	base := a.prefix + "miniere:1:"
	ttl, err := redis.Int(a.do("TTL", base+"chat:"+id))
	must(t, err)
	if ttl <= 0 || ttl > 120 {
		t.Fatalf("first message moved expiry, TTL %d", ttl)
	}
	mineAction(t, a, "dismiss", id)
	newID := mineAction(t, a, "join", "").ID
	chatPage(t, a, id, 0, "", "closed")
	chatPage(t, b, newID, 0, "wrong game", "closed")
	if page := chatPage(t, b, id, 0, "", "ok"); len(page.Lines) != 1 {
		t.Fatal("leaving closed the other player's chat")
	}
}
