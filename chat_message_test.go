package main

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/gomodule/redigo/redis"
)

func TestHomeChatSpacing(t *testing.T) {
	for _, test := range []struct{ in, out string }{
		{"ab" + strings.Repeat("\n", 159) + "cd", "ab\n\ncd"},
		{"one\n\u200b\n\u2800\n \t \n\n\u3164\ntwo", "one\n\ntwo"},
		{"\u2028one\u2029\u2028\u2028two\u2029", "one\n\ntwo"},
		{"\u200b\n\u2060\n\u00a0", ""},
		{"hi 👩‍💻\n    indented\n\nnext", "hi 👩‍💻\n    indented\n\nnext"},
	} {
		if actual := compactChatText(test.in); actual != test.out {
			t.Errorf("%q => %q", test.in, actual)
		}
	}
	s, room, u := chatVoters(t, 2)
	raw := "ab" + strings.Repeat("\n", 159) + "cd"
	row := roomRequest(t, u[0], "op", "send", "text", raw).Lines[0]
	key := s.prefix + "chat:" + row.ID
	if text, err := redis.String(room.do("HGET", key, "text")); err != nil || text != raw || row.HTML != "ab\n\ncd" {
		t.Fatal(text, err)
	}
	history := roomRequest(t, u[1], "op", "read").Lines[0]
	if history.Text != raw || history.HTML != "ab\n\ncd" {
		t.Fatal(history)
	}
	if string(body(raw)) != raw {
		t.Fatal("chat compaction changed normal comments")
	}
	code := "    one\n    \n    \n    three"
	indented := roomRequest(t, u[0], "op", "send", "text", code).Lines[0]
	if indented.Text != code || indented.HTML != "<pre><code>one\n\n\nthree</code></pre>" {
		t.Fatal(indented)
	}
	refused(t, u[0].chatSync(url.Values{"op": {"send"}, "text": {"\u2800\u200b"}}))
	balance(t, s, "alice", 10)
}

func TestHomeChatPrice(t *testing.T) {
	s, room, u := chatVoters(t, 2)
	q := u[0]
	free := strings.Repeat("ø", 480)
	nonce := strings.Repeat("a", 32)
	roomRequest(t, q, "op", "send", "text", free, "nonce", nonce, "cost", "3")
	roomRequest(t, q, "op", "send", "text", "one\n\ntwo\nthree")
	balance(t, s, "alice", 10)
	deny := func(text, price, id string) {
		t.Helper()
		refused(t, q.chatSync(url.Values{"op": {"send"}, "text": {text}, "cost": {price}, "nonce": {id}}))
	}
	deny(free+"ø", "", nonce)
	deny(free+"ø", "0", nonce)
	deny(free+"ø", "3", "wrong")
	deny("one\ntwo\nthree\nfour", "", nonce)
	deny(strings.Repeat("a", 1601), "3", nonce)
	balance(t, s, "alice", 10)
	for i, text := range []string{free + "ø", "a\n\nb\nc\nd"} {
		id := strings.Repeat(string(rune('b'+i)), 32)
		v := roomRequest(t, q, "op", "send", "text", text, "cost", "3", "nonce", id)
		if v.Balance == nil || *v.Balance != int64(10-3*(i+1)) || v.Lines[0].Text != text {
			t.Fatal(v.Balance)
		}
	}
	balance(t, s, "alice", 4)
	_, err := room.do("SET", s.prefix+"chat:say:alice", "9999999999999")
	must(t, err)
	deny(free+"ø", "3", nonce)
	balance(t, s, "alice", 4)
	_, err = s.do("HSET", s.prefix+"u:bruno", "balance", 2)
	must(t, err)
	q = u[1]
	deny(free+"ø", "3", nonce)
	balance(t, s, "bruno", 2)
	if n := len(roomRequest(t, q, "op", "read").Lines); n != 4 {
		t.Fatal(n)
	}
}

func TestHomeChatPaidRetry(t *testing.T) {
	s, room, u := chatVoters(t, 2)
	q := u[0]
	nonce := strings.Repeat("c", 32)
	text := strings.Repeat("🙂", 481)
	before, err := redis.Int(s.do("HGET", s.prefix+"u:alice", "spent"))
	must(t, err)
	// Interrupt between debit and delivery, even losing the room's reservation.
	_, err = q.payForChat(nonce)
	must(t, err)
	_, err = room.do("DEL", s.prefix+"chat:send:alice:"+nonce)
	must(t, err)
	balance(t, s, "alice", 7)
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		other := *q
		other.w = httptest.NewRecorder()
		wg.Add(1)
		go func() {
			defer wg.Done()
			if e := other.chatSync(url.Values{"op": {"send"}, "text": {text}, "nonce": {nonce}, "cost": {"3"}}); e != nil {
				t.Error(e)
			}
		}()
	}
	wg.Wait()
	balance(t, s, "alice", 7)
	if lines := roomRequest(t, u[1], "op", "read").Lines; len(lines) != 1 || lines[0].Text != text {
		t.Fatal(lines)
	}
	tx, err := redis.String(s.do("LINDEX", s.prefix+"transactions:alice", 0))
	must(t, err)
	if !strings.HasSuffix(tx, ":-3:7:chat-long:") {
		t.Fatal(tx)
	}
	spent, err := redis.Int(s.do("HGET", s.prefix+"u:alice", "spent"))
	if err != nil || spent != before+3 {
		t.Fatal(spent, err)
	}
	// The same client nonce on a different account is independent.
	roomRequest(t, u[1], "op", "send", "text", text, "nonce", nonce, "cost", "3")
	balance(t, s, "bruno", 7)
}
