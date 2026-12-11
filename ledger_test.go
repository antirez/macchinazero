package main

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func history(t *testing.T, q *request) []transaction {
	t.Helper()
	p := &page{request: q}
	must(t, p.loadTransactions(ledgerLimit))
	return p.Transactions
}

func TestStreetcredHistory(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	key := founder(t, s, "writer")
	founder(t, s, "reader")
	writer := authorRequest(t, s, "writer", now)
	reader := authorRequest(t, s, "reader", now)
	story := &item{content: content{Title: "Story"}}
	_, err := s.insert(story, "writer", "", "", now)
	must(t, err)
	comment := &item{Root: story.ID, Parent: story.ID, content: content{Text: "Comment"}}
	_, err = s.insert(comment, "writer", "", "", now)
	must(t, err)
	_, err = s.run(votes, "down", now, "reader", story.ID, 3)
	must(t, err)
	_, err = s.run(votes, "undo", now, "reader", story.ID)
	must(t, err)
	_, err = s.run(votes, "undo", now, "reader", story.ID)
	refused(t, err)
	_, err = s.run(votes, "up", now, "reader", comment.ID)
	must(t, err)
	_, err = s.run(votes, "love", now, "reader", comment.ID)
	must(t, err)
	if len(history(t, writer)) != 3 {
		t.Fatal("pending payment appeared early")
	}
	_, err = s.run(votes, "settle", now+60)
	must(t, err)
	got := history(t, writer)
	if len(got) != 4 || got[0].Amount != 1 || got[0].Balance != 4092 || got[0].Link != comment.Link() ||
		got[1].Amount != -1 || got[2].Amount != -4 || got[3].Amount != 4096 {
		t.Fatalf("bad author history: %+v", got)
	}
	for i := 0; i < 2; i++ {
		_, err = s.run(moderate, "report", now+61, "reader", comment.ID, 3, 0, "spam")
		must(t, err)
	}
	got = history(t, reader)
	if len(got) != 5 || got[0].Amount != -1 || got[0].Balance != 4093 || got[1].Amount != -2 ||
		got[2].Amount != 3 || got[2].Balance != 4096 || got[3].Amount != -3 {
		t.Fatalf("failed, repeated or free actions affected history: %+v", got)
	}
	must(t, writer.login("writer", key))
	session := writer.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	getPage(t, writer.app, "/account/streetcred", 303, nil)
	w := getPage(t, writer.app, "/account/streetcred?name=reader", 200, session)
	if w.Header().Get("Cache-Control") != "private, no-store" || strings.Contains(w.Body.String(), "Reported comment") ||
		!strings.Contains(w.Body.String(), "Upvote received") || strings.Contains(w.Body.String(), "/u/reader") {
		t.Fatal("account boundary or voter privacy broken")
	}
	if strings.Contains(getPage(t, writer.app, "/u/writer", 200, nil).Body.String(), "ledger") {
		t.Fatal("history leaked to a public profile")
	}
	_, err = s.run(moderate, "remove", now+62, "reader", story.ID, "")
	must(t, err)
	for _, row := range history(t, writer) {
		if row.Link != "" {
			t.Fatal("removed discussion remains linked")
		}
	}
}

func TestStreetcredTransfersAndHolds(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "sender")
	// The operator retired a previous account with this name.
	_, err := s.do("ZADD", s.prefix+"ledger:member", 1, "1:123:42:42:welcome:")
	must(t, err)
	_, err = s.run(accounts, "register", now, "member", digest(token()), token(), "network", "network", 192)
	must(t, err)
	sender := authorRequest(t, s, "sender", now)
	member := authorRequest(t, s, "member", now)
	nonce := token()
	_, err = s.run(accounts, "send", now, "sender", "member", 63, nonce)
	must(t, err)
	_, err = s.run(accounts, "send", now, "sender", "member", 63, nonce)
	refused(t, err)
	got := history(t, sender)
	if len(got) != 2 || got[0].Amount != -63 || got[0].Link != "/u/member" {
		t.Fatal("wrong gross transfer")
	}
	// One mining payment can be smaller than the regular five points.
	_, err = s.do("HSET", s.prefix+"u:member", "issued", now+600)
	must(t, err)
	_, err = s.run(accounts, "visit", now+601, "member", now+600)
	must(t, err)
	got = history(t, member)
	if len(got) != 3 || got[0].Amount != 2 || got[0].Balance != 100 || got[1].Amount != 56 || got[2].Amount != 42 {
		t.Fatalf("welcome, fee or cap mismatch: %+v", got)
	}
	_, err = s.run(communities, "propose", now+602, "member", "cats", 1)
	must(t, err)
	_, err = s.run(communities, "back", now+603, "sender", "cats")
	must(t, err)
	got = history(t, member)
	if got[0].Amount != 0 || got[0].Balance != 92 || got[1].Amount != -8 || got[1].Link != "/s/cats" {
		t.Fatal("opening charged twice or missing hold")
	}
	_, err = s.run(communities, "propose", now+604, "member", "dogs", 1)
	must(t, err)
	_, err = s.run(communities, "expire", now+604+proposalLifetime)
	must(t, err)
	if row := history(t, member)[0]; row.Amount != 8 || row.Balance != 92 || row.Link != "/s/dogs" {
		t.Fatal("missing expiry refund")
	}
}

func TestHistoryRetentionAndAnonymousPass(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	key := founder(t, s, "writer")
	q := authorRequest(t, s, "writer", now)
	story := &item{content: content{Title: "Story"}}
	_, err := s.insert(story, "writer", "", "", now)
	must(t, err)
	for i := 0; i <= ledgerLimit; i++ {
		_, err = s.insert(&item{Root: story.ID, Parent: story.ID, content: content{Text: "Reply"}}, "writer", "", "", now)
		must(t, err)
	}
	_, err = s.run(accounts, "pass", now, "writer")
	must(t, err)
	_, err = s.insert(&item{Author: "ghost-123", content: content{Title: "Anonymous"}}, "", "", token(), now)
	must(t, err)
	n, err := redis.Int(s.do("ZCARD", s.prefix+"ledger:writer"))
	must(t, err)
	got := history(t, q)
	if n != ledgerLimit || len(got) != ledgerLimit || got[0].Link != "" || got[0].Amount != -12 || got[0].Label != "" {
		t.Fatal("history unbounded or pass linked to a story")
	}
	for i := 1; i < len(got); i++ {
		if got[i].Balance+got[i-1].Amount != got[i-1].Balance {
			t.Fatal("same-second events out of order")
		}
	}
	must(t, q.login("writer", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	for path, want := range map[string]int{"/account": 3, "/account/streetcred": ledgerLimit} {
		body := getPage(t, q.app, path, 200, session).Body.String()
		if strings.Count(body, "<tr>") != want+1 {
			t.Fatalf("incorrect row count on %s", path)
		}
	}
}
