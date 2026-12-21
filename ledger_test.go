package main

import (
	"maps"
	"net/http/httptest"
	"net/url"
	"slices"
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

func checkSpent(t *testing.T, s *store, name string, want int64, partial bool) {
	t.Helper()
	u, err := s.lookup(name)
	must(t, err)
	if u.Spent != want || u.SpentPartial != partial {
		t.Fatalf("%s spent %d (partial %t), want %d (partial %t)", name, u.Spent, u.SpentPartial, want, partial)
	}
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
	checkSpent(t, s, "reader", 0, false)
	if len(history(t, writer)) != 3 {
		t.Fatal("pending payment appeared early")
	}
	_, err = s.run(votes, "settle", now+60)
	must(t, err)
	checkSpent(t, s, "reader", 2, false)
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
	checkSpent(t, s, "reader", 3, false)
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
	profile := getPage(t, writer.app, "/u/writer", 200, nil).Body.String()
	if !strings.Contains(profile, `<strong>5</strong> <img class="coin"`) || !strings.Contains(profile, `title="Streetcred"> spent`) ||
		!strings.Contains(profile, "<strong>1</strong> story") || !strings.Contains(profile, "<strong>1</strong> comment") || strings.Contains(profile, "4092") ||
		strings.Contains(profile, "Upvote received") || strings.Contains(profile, "ledger") {
		t.Fatal("public profile should show only total spending")
	}
	_, err = s.run(moderate, "remove", now+62, "reader", story.ID, "")
	must(t, err)
	checkSpent(t, s, "writer", 5, false)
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
	_, err := s.do("LPUSH", s.prefix+"transactions:member", "1:123:42:42:welcome:")
	must(t, err)
	_, err = s.run(accounts, "register", now, "member", digest(token()), token(), "network", "network", 192)
	must(t, err)
	sender := authorRequest(t, s, "sender", now)
	member := authorRequest(t, s, "member", now)
	nonce := token()
	receipt, err := s.run(accounts, "send", now, "sender", "member", 64, nonce)
	must(t, err)
	if sender.User.applyReceipt(receipt) != "57" || sender.User.Balance != 4032 || sender.User.BalanceSeq != 2 {
		t.Fatal("transfer receipt disagrees with the ledger")
	}
	_, err = s.run(accounts, "send", now, "sender", "member", 64, nonce)
	refused(t, err)
	got := history(t, sender)
	if len(got) != 2 || got[0].Amount != -64 || got[0].Link != "/u/member" {
		t.Fatal("wrong gross transfer")
	}
	// A 57-point transfer after fees brings the balance to 99.
	_, err = s.do("HSET", s.prefix+"u:member", "reading", 600)
	must(t, err)
	_, err = s.run(accounts, "visit", now+601, "member", now+600)
	must(t, err)
	got = history(t, member)
	if len(got) != 3 || got[0].Amount != 1 || got[0].Balance != 100 || got[1].Amount != 57 || got[2].Amount != 42 {
		t.Fatalf("welcome, fee or cap mismatch: %+v", got)
	}
	_, err = s.run(communities, "propose", now+602, "member", "cats", 1)
	must(t, err)
	checkSpent(t, s, "member", 0, false)
	_, err = s.run(communities, "back", now+603, "sender", "cats")
	must(t, err)
	checkSpent(t, s, "sender", 64+8, false)
	checkSpent(t, s, "member", 8, false)
	got = history(t, member)
	if got[0].Amount != 0 || got[0].Balance != 92 || got[1].Amount != -8 || got[1].Link != "/s/cats" {
		t.Fatal("opening charged twice or missing hold")
	}
	_, err = s.run(communities, "propose", now+604, "member", "dogs", 1)
	must(t, err)
	_, err = s.run(communities, "expire", now+604+proposalLifetime)
	must(t, err)
	checkSpent(t, s, "member", 8, false)
	if row := history(t, member)[0]; row.Amount != 8 || row.Balance != 92 || row.Link != "/s/dogs" {
		t.Fatal("missing expiry refund")
	}
}

func TestHistoryRetentionAndAnonymousCharge(t *testing.T) {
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
	_, err = s.insert(&item{Author: "ghost-123", content: content{Title: "Anonymous"}}, "writer", "", "", now)
	must(t, err)
	n, err := redis.Int(s.do("LLEN", s.prefix+"transactions:writer"))
	must(t, err)
	got := history(t, q)
	checkSpent(t, s, "writer", 4+ledgerLimit+1, false)
	if n != ledgerLimit || len(got) != ledgerLimit || got[0].Link != "" || got[0].Amount != -12 || got[0].Label != "" {
		t.Fatal("history unbounded or private charge linked to a story")
	}
	for i := 1; i < len(got); i++ {
		if got[i].Balance+got[i-1].Amount != got[i-1].Balance {
			t.Fatal("same-second events out of order")
		}
	}
	must(t, q.login("writer", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	for path, want := range map[string]int{"/account": 3, "/account/streetcred": ledgerPageSize} {
		body := getPage(t, q.app, path, 200, session).Body.String()
		if strings.Count(body, "<tr>") != want+1 {
			t.Fatalf("incorrect row count on %s", path)
		}
	}
	// Lose the counter as on a pre-upgrade installation. Reconstruct the
	// missing publications, even though all their timestamps are identical.
	_, err = s.do("HDEL", s.prefix+"u:writer", "spent")
	must(t, err)
	must(t, s.upgrade(spentUpgrade))
	checkSpent(t, s, "writer", 4+ledgerLimit+1, true)
}

func TestSpentUpgrade(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix() + 1
	for _, name := range []string{"writer", "voter", "reader"} {
		founder(t, s, name)
	}
	run := func(sc *redis.Script, args ...any) {
		t.Helper()
		_, err := s.run(sc, args...)
		must(t, err)
	}
	story := &item{content: content{Title: "News"}}
	_, err := s.insert(story, "writer", "", "", now)
	must(t, err)
	run(votes, "down", now, "voter", story.ID, 3)
	run(votes, "settle", now+60)
	run(communities, "propose", now, "voter", "cats", 1)
	run(communities, "back", now, "reader", "cats")
	// The voter and author predate the ledger. The reader has all receipts.
	_, err = s.do("DEL", s.prefix+"transactions:voter", s.prefix+"transactions:writer")
	must(t, err)
	next := func() int64 {
		t.Helper()
		it := &item{Root: story.ID, Parent: story.ID, content: content{Text: "Reply"}}
		_, err := s.insert(it, "writer", "", "", now+61)
		must(t, err)
		return it.ID
	}
	removed, live, pending := next(), next(), next()
	run(votes, "up", now+61, "voter", removed)
	run(moderate, "delete", now+62, "writer", removed, "", 0)
	run(votes, "up", now+61, "voter", live)
	run(votes, "down", now+61, "reader", live, 2)
	run(votes, "undo", now+62, "reader", live)
	run(votes, "settle", now+121) // One refund, one paid vote.
	run(votes, "up", now+122, "voter", pending)
	checkSpent(t, s, "voter", 3+8+2, false)
	checkSpent(t, s, "reader", 8, false)

	for _, name := range []string{"writer", "voter", "reader"} {
		_, err = s.do("HDEL", s.prefix+"u:"+name, "spent")
		must(t, err)
	}
	cursor, err := s.run(spentUpgrade)
	must(t, err)
	if cursor == "done" {
		t.Fatal("expected a resumable upgrade")
	}
	must(t, s.upgrade(spentUpgrade))
	checkSpent(t, s, "writer", 4+3, true)
	checkSpent(t, s, "voter", 3+8+2, true)
	checkSpent(t, s, "reader", 8, false)
	balance(t, s, "voter", 4096-3-8-2-2)
	run(votes, "settle", now+182)
	run(votes, "settle", now+183)
	must(t, s.upgrade(spentUpgrade))
	checkSpent(t, s, "voter", 3+8+2+2, true)
	checkSpent(t, s, "writer", 4+3, true)
}

func TestReconcilePartialSpending(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix() + 1
	for _, name := range []string{"writer", "reader", "older", "recent"} {
		founder(t, s, name)
	}
	run := func(cmd string, args ...any) {
		t.Helper()
		_, err := s.do(cmd, args...)
		must(t, err)
	}
	story := &item{content: content{Title: "Long story", Text: strings.Repeat("x", 6000)}}
	_, err := s.insert(story, "writer", "", "", now)
	must(t, err)
	comment := &item{Root: story.ID, Parent: story.ID, content: content{Text: "Deleted"}}
	_, err = s.insert(comment, "writer", "", "", now)
	must(t, err)
	_, err = s.run(moderate, "delete", now, "writer", comment.ID, "", 0)
	must(t, err)
	_, err = s.run(votes, "down", now, "reader", story.ID, 3)
	must(t, err)
	_, err = s.run(votes, "settle", now+60)
	must(t, err)
	run("DEL", s.prefix+"transactions:reader", s.prefix+"transactions:writer")

	// Only the extension receipt survives. The later post and vote have
	// both an item record and a receipt, so each must count only once.
	writer := authorRequest(t, s, "writer", now+61)
	must(t, writer.changeItem("/edit", url.Values{"id": {num(story.ID)}, "title": {story.Title},
		"text": {strings.Repeat("x", 21000)}, "price": {"2"}, "version": {"0"}}))
	next := &item{content: content{Title: "Another story"}}
	_, err = s.insert(next, "writer", "", "", now+61)
	must(t, err)
	_, err = s.run(votes, "up", now+61, "reader", next.ID)
	must(t, err)
	_, err = s.run(votes, "settle", now+121)
	must(t, err)
	_, err = s.insert(&item{Author: "ghost-123", content: content{Title: "Private"}}, "writer", "", "", now+122)
	must(t, err)
	// Simulate an installation that already completed the original upgrade.
	run("SET", s.prefix+"member-seq", 5000)
	run("HSET", s.prefix+"spent:upgrade", "phase", "done")
	run("HSET", s.prefix+"u:writer", "spent", 11, "spent_partial", 1)
	run("HSET", s.prefix+"u:reader", "spent", 2, "spent_partial", 1)
	run("HSET", s.prefix+"u:older", "spent", 190, "spent_partial", 1)
	run("LPUSH", s.prefix+"transactions:older", "2:123:8:4096:miniere-prize:")
	run("HSET", s.prefix+"u:recent", "spent", 27)
	before := history(t, writer)
	cursor, err := s.run(spentUpgrade)
	must(t, err)
	if cursor == "done" {
		t.Fatal("skipped accounts with previously reconstructed totals")
	}
	checkSpent(t, s, "reader", 2, true)
	must(t, s.upgrade(spentUpgrade))
	must(t, s.upgrade(spentUpgrade))
	checkSpent(t, s, "writer", 8+1+4, true)
	checkSpent(t, s, "reader", 3+2, true)
	checkSpent(t, s, "older", 190, true)
	checkSpent(t, s, "recent", 27, false)
	balance(t, s, "reader", 4096-3-2)
	if !slices.Equal(before, history(t, writer)) {
		t.Fatal("recovery changed private receipts")
	}
	n, err := redis.Int(s.do("EXISTS", s.prefix+"spent:upgrade:pending", s.prefix+"spent:upgrade:u:writer"))
	must(t, err)
	if n != 0 {
		t.Fatal("recovery retained temporary data")
	}
	profile := getPage(t, writer.app, "/u/older", 200, nil).Body.String()
	if !strings.Contains(profile, `<span><strong>190</strong> <img class="coin"`) {
		t.Fatal("older accounts should display an unmarked spending total")
	}
}

func TestSpentUpgradeRetriesFailedBatches(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix() + 1
	run := func(cmd string, args ...any) {
		t.Helper()
		_, err := s.do(cmd, args...)
		must(t, err)
	}
	for _, name := range []string{"writer", "reader"} {
		founder(t, s, name)
	}
	for range 2 {
		_, err := s.insert(&item{content: content{Title: "Story"}}, "writer", "", "", now)
		must(t, err)
	}
	_, err := s.run(votes, "down", now, "reader", 1, 3)
	must(t, err)
	_, err = s.run(votes, "settle", now+60)
	must(t, err)
	for _, name := range []string{"writer", "reader"} {
		run("HSET", s.prefix+"u:"+name, "spent", 0, "spent_partial", 1)
		run("DEL", s.prefix+"transactions:"+name)
	}
	run("ZADD", s.prefix+"subs", now, "cats", now, "dogs")
	run("RPUSH", s.prefix+"founders:cats", "reader")

	// Force an error on the second record in each phase. Redis retains
	// the first record's writes even though the batch cursor hasn't moved.
	for _, key := range []string{"transactions:reader", "founders:dogs", "i:2:votes"} {
		run("SET", s.prefix+key, "invalid type")
		if err := s.upgrade(spentUpgrade); err == nil {
			t.Fatalf("expected a batch error at %s", key)
		}
		run("DEL", s.prefix+key)
	}
	must(t, s.upgrade(spentUpgrade))
	checkSpent(t, s, "writer", 4+4, true)
	checkSpent(t, s, "reader", 8+3, true)
}

func TestLedgerUpgrade(t *testing.T) {
	s := testStore(t)
	run := func(cmd string, args ...any) {
		t.Helper()
		_, err := s.do(cmd, args...)
		must(t, err)
	}
	// A full old ledger whose first receipts were already trimmed. The
	// other members include one with no history and span two batches.
	for i := 1; i <= 9; i++ {
		name := "member" + num(int64(i))
		run("ZADD", s.prefix+"members", i, name)
		run("HSET", s.prefix+"u:"+name, "tx", 0, "balance", 42, "held", 8, "spent", 11)
	}
	u, old, list := s.prefix+"u:member1", s.prefix+"ledger:member1", s.prefix+"transactions:member1"
	run("HSET", u, "tx", 311)
	for i := int64(212); i <= 311; i++ {
		run("ZADD", old, i, num(i)+":123:1:42:received:alice")
	}
	want, err := redis.Strings(s.do("ZREVRANGE", old, 0, -1))
	must(t, err)
	before, err := redis.StringMap(s.do("HGETALL", u))
	must(t, err)
	run("HSET", s.prefix+"u:member9", "tx", 1)
	run("ZADD", s.prefix+"ledger:member9", 1, "1:123:42:42:welcome:")
	cursor, err := s.run(ledgerUpgrade)
	must(t, err)
	if cursor != "copy:8" {
		t.Fatal(cursor)
	}
	// A conflict during verification must leave all sources untouched.
	conflict := s.prefix + "transactions:member9"
	run("RPUSH", conflict, "different")
	if err := s.upgrade(ledgerUpgrade); err == nil {
		t.Fatal("mismatched copy accepted")
	}
	count, err := redis.Int(s.do("ZCARD", old))
	must(t, err)
	if count != 100 {
		t.Fatal("premature deletion")
	}
	run("DEL", conflict)
	// Simulate retrying the first batch after a lost checkpoint.
	run("DEL", s.prefix+"upgrade:ledger")
	for _, step := range []string{"copy:8", "clean:0", "clean:8"} {
		cursor, err = s.run(ledgerUpgrade)
		must(t, err)
		if cursor != step {
			t.Fatalf("got %s want %s", cursor, step)
		}
	}
	must(t, s.upgrade(ledgerUpgrade))
	must(t, s.upgrade(ledgerUpgrade))
	n, err := redis.Int(s.do("EXISTS", old, s.prefix+"ledger:member9", s.prefix+"transactions:member2", s.prefix+"upgrade:ledger:probe"))
	must(t, err)
	got, err := redis.Strings(s.do("LRANGE", list, 0, -1))
	must(t, err)
	after, err := redis.StringMap(s.do("HGETALL", u))
	must(t, err)
	if n != 0 || !slices.Equal(got, want) || !maps.Equal(before, after) {
		t.Fatal("wrong keys, receipt order or account counters after migration")
	}
}

func TestLedgerPagination(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	q := authorRequest(t, s, "writer", now)
	story := &item{content: content{Title: "Story"}}
	_, err := s.insert(story, "writer", "", "", now)
	must(t, err)
	reply := func() {
		_, err := s.insert(&item{Root: story.ID, Parent: story.ID, content: content{Text: "Reply"}}, "writer", "", "", now)
		must(t, err)
	}
	for range 98 {
		reply()
	}
	const path = "/account/streetcred"
	pageAt := func(first int64) *page {
		p := &page{request: q, Path: path}
		must(t, p.transactionPage(first))
		return p
	}
	first := pageAt(0)
	if first.Next != path+"?from=50" || first.Prev != "" || len(first.Transactions) != 50 {
		t.Fatal("incorrect first page")
	}
	reply()
	second := pageAt(50)
	if second.Next != "" || second.Prev != path+"?from=100" || len(second.Transactions) != 50 ||
		first.Transactions[49].Balance+1 != second.Transactions[0].Balance ||
		second.Transactions[49].Amount != 4096 || !slices.Equal(first.Transactions, pageAt(100).Transactions) {
		t.Fatal("a concurrent charge shifted history between pages")
	}
}
