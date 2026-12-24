package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func chatVoters(t *testing.T, n int) (*store, *store, []*request) {
	t.Helper()
	s, now, _ := moderatorFixture(t)
	volatile := testStore(t)
	room := &chatRoom{pool: volatile.primary}
	var users []*request
	for i, name := range []string{"alice", "bruno", "carol", "david", "elena", "operator"} {
		_, err := s.do("HSET", s.prefix+"u:"+name, "balance", 10)
		must(t, err)
		grantChatPass(t, s, name)
		q := authorRequest(t, s, name, now)
		q.room = room
		if i < n {
			roomRequest(t, q, "op", "read")
		}
		users = append(users, q)
	}
	return s, volatile, users
}

func TestHomeChatBan(t *testing.T) {
	s, volatile, u := chatVoters(t, 4)
	a, b, c, target, late := u[0], u[1], u[2], u[3], u[4]
	// Opening multiple tabs never increases the threshold.
	roomRequest(t, a, "op", "read")
	line := roomRequest(t, target, "op", "send", "text", "the original").Lines[0].ID
	deny := func(who *request, op, id string) {
		t.Helper()
		refused(t, who.chatSync(url.Values{"op": {op}, "id": {id}}))
	}
	deny(target, "request-ban", line)
	deny(a, "request-ban", "1-0")
	deny(late, "request-ban", line)
	vote := roomRequest(t, a, "op", "request-ban", "id", line, "target", "elena", "active", "1")
	v := vote.Ballot
	if v == nil || v.Yes != 1 || v.Need != 3 || !v.Voted || v.Target != "david" || v.Source != line || v.Late || vote.Balance == nil || *vote.Balance != 9 {
		t.Fatal(v)
	}
	if d := v.Ends - vote.Now; d < 118000 || d > 120000 {
		t.Fatal("wrong deadline", d)
	}
	if n, err := redis.Int(s.do("PTTL", s.prefix+"chat-ballot")); err != nil || n < 118000 || n > 120000 {
		t.Fatal(n, err)
	}
	if !roomRequest(t, late, "op", "read").Ballot.Late {
		t.Fatal("late user eligible")
	}
	deny(late, "support-ban", v.ID)
	deny(a, "support-ban", v.ID)
	deny(b, "request-ban", line)
	deny(target, "support-ban", v.ID)
	deny(b, "support-ban", token())
	if view := roomRequest(t, b, "op", "read").Ballot; view.Voted || view.Late || view.Need != 3 {
		t.Fatal(view)
	}
	step := roomRequest(t, b, "op", "support-ban", "id", v.ID)
	if !step.Ballot.Voted || step.Ballot.Yes != 2 || step.Ballot.Passed || step.Ballot.Ends != v.Ends || *step.Balance != 9 {
		t.Fatal(step.Ballot)
	}
	// The same poll stays open at exactly half even after a departure.
	_, err := volatile.do("ZREM", s.prefix+"chat:participants", "alice")
	must(t, err)
	if roomRequest(t, target, "op", "read").Ballot.Need != 3 {
		t.Fatal("moving majority")
	}
	final := roomRequest(t, c, "op", "support-ban", "id", v.ID)
	if !final.Ballot.Passed || final.Ballot.Target != "david" || *final.Balance != 9 {
		t.Fatal(final)
	}
	if active, err := redis.Bool(volatile.do("EXISTS", s.prefix+"chat:arrival:david")); err != nil || active {
		t.Fatal("banned member still in room", err)
	}
	deny(c, "support-ban", v.ID)
	for i, q := range u {
		want := int64(10)
		if i < 3 {
			want--
			tx, err := redis.String(s.do("LINDEX", s.prefix+"transactions:"+q.User.Name, 0))
			must(t, err)
			if !strings.HasSuffix(tx, ":-1:9:chat-vote:") {
				t.Fatal("receipt", tx)
			}
		}
		balance(t, s, q.User.Name, want)
	}
	key := s.prefix + "chat-ban:david"
	if ttl, err := redis.Int(s.do("PTTL", key)); err != nil || ttl < 3598000 || ttl > 3600000 {
		t.Fatal("ban duration", ttl, err)
	}
	if leaked, _ := redis.Bool(s.do("EXISTS", s.prefix+"chat:"+line)); leaked {
		t.Fatal("chat message in primary database")
	}
	if n, _ := redis.Int(s.do("HEXISTS", s.prefix+"chat-ballot", "v:alice")); n != 0 {
		t.Fatal("voter survived decision")
	}
	for _, op := range []string{"read", "send", "react", "older", "request-ban", "support-ban"} {
		id := line
		if op == "support-ban" {
			id = v.ID
		}
		refused(t, target.chatSync(url.Values{"op": {op}, "id": {id}, "text": {"hello"}, "cursor": {line}, "kind": {"love"}}))
	}
	if _, err := target.chatAccess("-", "", ""); err == nil || target.w.Header().Get("Retry-After") == "" {
		t.Fatal("room still accessible", err)
	}
	if got, _ := redis.String(s.do("HGET", s.prefix+"u:david", "blocked:")); got != "" {
		t.Fatal("chat vote created a site ban")
	}
	story := &item{content: content{Title: "Chat bans are scoped"}}
	_, err = s.insert(story, "david", "", "", time.Now().Unix())
	must(t, err)
	_, err = s.do("PEXPIREAT", key, 1)
	must(t, err)
	roomRequest(t, target, "op", "send", "text", "back")
}

func TestHomeChatBanExpiry(t *testing.T) {
	s, _, u := chatVoters(t, 2)
	a, b, c := u[0], u[1], u[2]
	line := roomRequest(t, b, "op", "send", "text", "chat").Lines[0].ID
	deny := func(q *request, op, id string) {
		t.Helper()
		refused(t, q.chatSync(url.Values{"op": {op}, "id": {id}}))
	}
	deny(a, "request-ban", line)
	balance(t, s, "alice", 10)
	roomRequest(t, c, "op", "read")
	v := roomRequest(t, a, "op", "request-ban", "id", line).Ballot
	if v.Need != 2 {
		t.Fatal(v)
	}
	_, err := s.do("HSET", s.prefix+"u:carol", "balance", 0)
	must(t, err)
	deny(c, "support-ban", v.ID)
	balance(t, s, "carol", 0)
	_, err = s.do("HSET", s.prefix+"u:carol", "balance", 10, "blocked:", time.Now().Unix()+1000)
	must(t, err)
	deny(c, "support-ban", v.ID)
	_, err = s.do("HDEL", s.prefix+"u:carol", "blocked:")
	must(t, err)
	_, err = s.do("PEXPIREAT", s.prefix+"chat-ballot", 1)
	must(t, err)
	deny(c, "support-ban", v.ID)
	deny(c, "request-ban", line)
	next := roomRequest(t, c, "op", "send", "text", "other").Lines[0].ID
	deny(a, "request-ban", next)
	balance(t, s, "carol", 10)
	balance(t, s, "alice", 9)
	if roomRequest(t, b, "op", "read").Ballot != nil {
		t.Fatal("expired vote")
	}
	nextVote := roomRequest(t, b, "op", "request-ban", "id", next).Ballot
	if nextVote.ID == v.ID {
		t.Fatal("stale ID")
	}
	deny(a, "support-ban", v.ID)
	balance(t, s, "alice", 9)
}

func TestHomeChatBanConcurrent(t *testing.T) {
	s, _, u := chatVoters(t, 5)
	line := roomRequest(t, u[4], "op", "send", "text", "chat").Lines[0].ID
	race := func(op, id string, voters ...*request) {
		var wg sync.WaitGroup
		for i := 0; i < 16; i++ {
			q := *voters[i%len(voters)]
			q.w = httptest.NewRecorder()
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := q.chatSync(url.Values{"op": {op}, "id": {id}}); err != nil {
					if prob, ok := err.(*problem); !ok || prob.code != http.StatusBadRequest {
						t.Errorf("unexpected vote error: %v", err)
					}
				}
			}()
		}
		wg.Wait()
	}
	race("request-ban", line, u[0])
	v := roomRequest(t, u[1], "op", "read").Ballot
	if v == nil || v.Yes != 1 || v.Need != 3 {
		t.Fatal(v)
	}
	race("support-ban", v.ID, u[1])
	if roomRequest(t, u[2], "op", "read").Ballot.Yes != 2 {
		t.Fatal("duplicate vote")
	}
	race("support-ban", v.ID, u[2], u[3])
	if !roomRequest(t, u[0], "op", "read").Ballot.Passed {
		t.Fatal("no decision")
	}
	total := 0
	for i, q := range u {
		b, err := redis.Int(s.do("HGET", s.prefix+"u:"+q.User.Name, "balance"))
		must(t, err)
		if b < 9 || b > 10 || i == 4 && b != 10 {
			t.Fatal(i, b)
		}
		total += 10 - b
	}
	if total != 3 {
		t.Fatal("wrong charge", total)
	}
}
