package main

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func grantChatPass(t *testing.T, s *store, names ...string) {
	t.Helper()
	for _, name := range names {
		_, err := s.do("SET", s.prefix+"chat-pass:"+name, time.Now().Add(8*time.Hour).UnixMilli(), "EX", 28800)
		must(t, err)
	}
}

func TestHomeChatPass(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	room := &chatRoom{pool: testStore(t).primary}
	a, b := authorRequest(t, s, "alice", now), authorRequest(t, s, "david", now)
	a.room, b.room = room, room
	key, user := s.prefix+"chat-pass:alice", s.prefix+"u:alice"
	grantChatPass(t, s, "david")
	line := roomRequest(t, b, "op", "send", "text", "hello").Lines[0].ID
	roomRequest(t, b, "op", "react", "id", line, "kind", "love")
	setBalance := func(n int) {
		_, err := s.do("HSET", user, "balance", n)
		must(t, err)
	}
	initialSpent, err := redis.Int(s.do("HGET", user, "spent"))
	must(t, err)
	setBalance(0)
	readOnly := func() {
		t.Helper()
		v := roomRequest(t, a, "op", "read")
		if v.PassUntil != 0 || v.Active != 2 || len(v.Lines) == 0 || v.Lines[len(v.Lines)-1].Counts[0] != 1 {
			t.Fatal(v)
		}
		for _, f := range []url.Values{
			{"op": {"send"}, "text": {"no"}, "PassUntil": {"9999999999999"}},
			{"op": {"send"}, "text": {strings.Repeat("x", 481)}, "cost": {"3"}, "nonce": {strings.Repeat("a", 32)}},
			{"op": {"react"}, "id": {line}, "kind": {"thanks"}},
			{"op": {"request-ban"}, "id": {line}},
		} {
			refused(t, a.chatSync(f))
		}
	}
	readOnly()
	join := url.Values{"op": {"join"}, "cost": {"1"}}
	refused(t, a.chatSync(join))
	balance(t, s, "alice", 0)
	setBalance(2)
	// Model an action reaching the room after authorization on the site.
	_, err = s.do("SET", key, time.Now().Add(-time.Second).UnixMilli(), "EX", 2)
	must(t, err)
	refused(t, a.chatSync(url.Values{"op": {"send"}, "text": {"too late"}}))
	_, err = s.do("DEL", key)
	must(t, err)
	for _, cost := range []string{"", "0", "3", "5"} {
		refused(t, a.chatSync(url.Values{"op": {"join"}, "cost": {cost}}))
	}
	balance(t, s, "alice", 2)
	_, err = s.do("SET", s.prefix+"chat-ban:alice", now*1000+60000, "EX", 60)
	must(t, err)
	refused(t, a.chatSync(join))
	_, err = s.do("DEL", s.prefix+"chat-ban:alice")
	must(t, err)
	balance(t, s, "alice", 2)
	// Simultaneous confirmations from several tabs must buy just one window.
	before := time.Now().UnixMilli()
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		q := *a
		q.w = httptest.NewRecorder()
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := q.chatSync(join); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	balance(t, s, "alice", 1)
	until, err := redis.Int64(s.do("PEXPIRETIME", key))
	must(t, err)
	if span := until - before; span < 28800000 || span > 28805000 {
		t.Fatal(span)
	}
	spent, err := redis.Int(s.do("HGET", user, "spent"))
	must(t, err)
	if spent-initialSpent != 1 {
		t.Fatal("pass spending", spent-initialSpent)
	}
	tx, err := redis.String(s.do("LINDEX", s.prefix+"transactions:alice", 0))
	must(t, err)
	if !strings.HasSuffix(tx, ":-1:1:chat-pass:") {
		t.Fatal(tx)
	}
	other := authorRequest(t, s, "alice", now)
	other.room = room
	if v := roomRequest(t, other, "op", "read"); v.PassUntil != until {
		t.Fatal(v)
	}
	roomRequest(t, a, "op", "react", "id", line, "kind", "thanks")
	roomRequest(t, a, "op", "send", "text", "ok")
	if v := roomRequest(t, a, "op", "join", "cost", "1"); v.PassUntil != until || *v.Balance != 1 {
		t.Fatal(v)
	}
	_, err = s.do("PEXPIREAT", key, 1)
	must(t, err)
	readOnly()
	balance(t, s, "alice", 1)
	if v := roomRequest(t, a, "op", "join", "cost", "1"); v.PassUntil <= v.Now || *v.Balance != 0 {
		t.Fatal(v)
	}
	// The receipt sent to other tabs must describe the charge, even if
	// the session was read before it was made.
	snapshot, err := s.lookup("alice")
	must(t, err)
	want := "0:" + num(snapshot.BalanceSeq) + ":" + num(snapshot.Held)
	if got := a.w.Header().Get("X-Streetcred"); got != want {
		t.Errorf("pass receipt = %q, want %q", got, want)
	}
	roomRequest(t, a, "op", "send", "text", "still here")
	balance(t, s, "alice", 0)
}

func TestHomeChatPassVoters(t *testing.T) {
	s, _, u := chatVoters(t, 3)
	line := roomRequest(t, u[2], "op", "send", "text", "hi").Lines[0].ID
	_, err := s.do("DEL", s.prefix+"chat-pass:david")
	must(t, err)
	roomRequest(t, u[3], "op", "read")
	vote := roomRequest(t, u[0], "op", "request-ban", "id", line)
	if vote.Active != 4 || vote.Ballot == nil || vote.Ballot.Need != 2 {
		t.Fatal(vote)
	}
	support := url.Values{"op": {"support-ban"}, "id": {vote.Ballot.ID}}
	refused(t, u[3].chatSync(support))
	if !roomRequest(t, u[3], "op", "join", "cost", "1").Ballot.Late {
		t.Fatal("reader gained vote on an existing ballot")
	}
	refused(t, u[3].chatSync(support))
	balance(t, s, "david", 9)
	// Expiry after the room heartbeat must block the debit on the site.
	_, err = s.do("DEL", s.prefix+"chat-pass:bruno")
	must(t, err)
	refused(t, u[1].chatSync(support))
	balance(t, s, "bruno", 10)
}
