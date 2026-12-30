package main

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func endWelcomeGifts(t *testing.T, s *store) {
	t.Helper()
	_, err := s.do("SET", s.prefix+"welcome:count", 1000)
	must(t, err)
}

func TestStoryRewardTiers(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	_, err := s.run(accounts, "register", now, "writer", digest(token()), token(), "local", "local", 192)
	must(t, err)
	story := &item{content: content{Title: "A discovery"}}
	_, err = s.insert(story, "writer", "", "", now)
	must(t, err)
	writer := authorRequest(t, s, "writer", now)
	start := writer.User.Balance
	var earned int64
	for n := 1; n <= 32; n++ {
		reader := fmt.Sprintf("reader%d", n)
		_, err = s.run(accounts, "register", now, reader, digest(token()), token(), reader, reader, 192)
		must(t, err)
		_, err = s.run(votes, "up", now, reader, story.ID)
		must(t, err)
		_, err = s.run(votes, "settle", now+59)
		must(t, err)
		balance(t, s, "writer", start+earned)
		_, err = s.run(votes, "settle", now+60)
		must(t, err)
		switch n {
		case 1, 2, 3, 4, 6, 8, 10, 12, 16, 20, 24, 28:
			earned++
		}
		user, err := s.lookup("writer")
		must(t, err)
		if got := user.Balance - start; got != earned {
			t.Fatalf("after %d upvotes earned %d, want %d", n, got, earned)
		}
	}
	it, err := s.get(story.ID, "")
	must(t, err)
	if it.Score != 32 {
		t.Fatal("reward ceiling capped the public score")
	}
	var payments int
	for _, tx := range history(t, writer) {
		if tx.Reason == "Upvote received on" && tx.Amount == 1 {
			payments++
		}
	}
	if payments != 12 {
		t.Fatalf("got %d reward transactions, want 12", payments)
	}
}

func TestExistingStoryRewardProgress(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	for _, name := range []string{"writer", "first", "second", "third", "fourth"} {
		founder(t, s, name)
	}
	story := &item{content: content{Title: "Already at the old limit"}}
	_, err := s.insert(story, "writer", "", "", now)
	must(t, err)
	_, err = s.do("HSET", s.prefix+"i:"+num(story.ID), "score", 40, "paid", 4)
	must(t, err)
	_, err = s.do("HSET", s.prefix+"u:writer", "balance", 100)
	must(t, err)
	vote := func(op, reader string, id int64) {
		t.Helper()
		_, err := s.run(votes, op, now, reader, id, 3)
		must(t, err)
		_, err = s.run(votes, "settle", now+60)
		must(t, err)
	}
	// A partial reward must leave both daily payments available for
	// comments. A reader who exhausted both cannot advance the story.
	vote("up", "first", story.ID)
	balance(t, s, "writer", 100)
	for range 2 {
		reply := &item{Root: story.ID, Parent: story.ID, content: content{Text: "Reply"}}
		_, err := s.insert(reply, "writer", "", "", now)
		must(t, err)
		vote("up", "first", reply.ID)
		vote("up", "second", reply.ID)
	}
	balance(t, s, "writer", 102)
	vote("up", "second", story.ID)
	vote("down", "third", story.ID)
	balance(t, s, "writer", 102)
	vote("up", "fourth", story.ID)
	balance(t, s, "writer", 103)
}

func TestLastWelcomeGift(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	key := s.prefix + "welcome:count"
	_, err := s.do("SET", key, 998)
	must(t, err)
	_, err = s.run(accounts, "register", now, "early", digest(token()), "once", "local", "local", 192)
	must(t, err)
	balance(t, s, "early", 42)
	// Neither an existing username nor a reused signup proof takes a place.
	_, err = s.run(accounts, "register", now, "early", digest(token()), token(), "local", "local", 192)
	refused(t, err)
	_, err = s.run(accounts, "register", now, "retry", digest(token()), "once", "local", "local", 192)
	refused(t, err)
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			if _, err := s.run(accounts, "register", now, name, digest(token()), token(), "local", "local", 192); err != nil {
				t.Error(err)
			}
		}(fmt.Sprintf("reader%d", i))
	}
	wg.Wait()
	winners := 0
	for i := 0; i < 6; i++ {
		u, err := s.lookup(fmt.Sprintf("reader%d", i))
		must(t, err)
		if u.Welcome {
			winners++
			balance(t, s, u.Name, 42)
		} else {
			balance(t, s, u.Name, 0)
		}
		if u.Founder || u.Mod {
			t.Fatal("welcome gift changed roles")
		}
	}
	n, err := redis.Int(s.do("GET", key))
	must(t, err)
	if n != 1000 || winners != 1 {
		t.Fatalf("%d gifts recorded, %d winners of last place", n, winners)
	}
}

func TestMiningRetriesPayOnce(t *testing.T) {
	s := testStore(t)
	endWelcomeGifts(t, s)
	now := time.Now().Unix()
	_, err := s.run(accounts, "register", now, "reader", digest(token()), token(), "local", "local", 192)
	must(t, err)
	read := func(at int64, want string) {
		t.Helper()
		got, err := s.run(accounts, "reading", at, "reader")
		must(t, err)
		if got != want {
			t.Fatalf("reading at +%d: got %s, want %s", at-now, got, want)
		}
	}
	for i := int64(0); i < 600; i += 30 {
		read(now+i, "wait")
	}
	first := now + 600
	read(first, "ready")
	read(first+1, "ready")

	// Both tabs finish, and each delivery is retried. Only one receipt
	// can consume the accumulated reading time.
	paid := first + 2
	results := make(chan error, 4)
	for _, stamp := range []int64{first, first + 1, first, first + 1} {
		go func() {
			_, err := s.run(accounts, "visit", paid, "reader", stamp)
			results <- err
		}()
	}
	successes := 0
	for range 4 {
		if err := <-results; err == nil {
			successes++
		} else {
			refused(t, err)
		}
	}
	if successes != 1 {
		t.Fatalf("credited %d proofs for one reading period", successes)
	}
	balance(t, s, "reader", 5)
	q := authorRequest(t, s, "reader", paid)
	if len(history(t, q)) != 1 || q.EarnedToday() != 5 {
		t.Fatal("wrong number of mining receipts or daily earnings")
	}

	// The first tickets are still signed and unexpired when the next
	// reward becomes available. Neither can claim that reward.
	for i := int64(0); i < 600; i += 30 {
		read(paid+i, "wait")
	}
	next := paid + 600
	read(next, "ready")
	for _, stamp := range []int64{first, first + 1} {
		_, err = s.run(accounts, "visit", next, "reader", stamp)
		refused(t, err)
	}
	_, err = s.run(accounts, "visit", next, "reader", next)
	must(t, err)
	balance(t, s, "reader", 10)
}

func TestMiningOneWaitPerAbsence(t *testing.T) {
	s := testStore(t)
	endWelcomeGifts(t, s)
	now := time.Now().Unix()
	_, err := s.run(accounts, "register", now, "reader", digest(token()), token(), "local", "local", 192)
	must(t, err)
	read := func(at int64, want string) {
		t.Helper()
		state, err := s.run(accounts, "reading", at, "reader")
		must(t, err)
		if state != want {
			t.Fatalf("reading at +%d: got %s, want %s", at-now, state, want)
		}
	}
	claim := func(at int64) {
		t.Helper()
		read(at, "ready")
		_, err := s.run(accounts, "visit", at, "reader", at)
		must(t, err)
	}

	// Start at signup, then return after increasingly long absences.
	paid := now
	for _, tc := range []struct{ gap, wait int64 }{
		{0, 600}, {86399, 600}, {86400, 1200}, {2 * 86400, 2400}, {10 * 86400, 76800},
	} {
		back := paid + tc.gap
		for i := int64(0); i < 600; i += 30 {
			read(back+i, "wait")
		}
		due := back + tc.wait
		if tc.wait > 600 {
			read(back+600, "wait")
			read(due-1, "wait")
			_, err := s.run(accounts, "visit", due, "reader", due-1)
			refused(t, err)
		}
		read(due, "ready")
		// Leaving mid-proof must not restart a wait that was already served.
		if tc.gap == 10*86400 {
			due += 2 * 86400
		}
		claim(due)
		// No posts, votes or comments between these rewards.
		for i := int64(30); i < 600; i += 30 {
			read(due+i, "wait")
		}
		paid = due + 600
		claim(paid)
	}
}

func TestMiningLegacyWaitAfterPayment(t *testing.T) {
	s := testStore(t)
	endWelcomeGifts(t, s)
	now := time.Now().Unix()
	for _, banked := range []int64{0, 300, 600} {
		name := fmt.Sprintf("reader%d", banked)
		_, err := s.run(accounts, "register", now-10*86400, name, digest(token()), token(), "local", "local", 192)
		must(t, err)
		// Old code paid the reader and immediately imposed 21h20m more.
		_, err = s.do("HSET", s.prefix+"u:"+name, "balance", 5, "reading", banked,
			"last", now+banked, "next", now+76800)
		must(t, err)
		for i := banked; i <= 600; i += 30 {
			state, err := s.run(accounts, "reading", now+i, name)
			must(t, err)
			if (i < 600 && state != "wait") || (i == 600 && state != "ready") {
				t.Fatalf("%s at +%d: %s", name, i, state)
			}
		}
		_, err = s.run(accounts, "visit", now+600, name, now)
		refused(t, err)
		_, err = s.run(accounts, "visit", now+600, name, now+600)
		must(t, err)
		balance(t, s, name, 10)
	}
}

func TestMiningTiers(t *testing.T) {
	s := testStore(t)
	founder(t, s, "reader")
	now := (time.Now().Unix()/86400 + 1) * 86400
	key := s.prefix + "u:reader"
	for i, trial := range []struct{ start, used, want int }{
		{0, 0, 5}, {5, 0, 5}, {9, 0, 5},
		{10, 0, 2}, {42, 0, 2}, {49, 0, 2},
		{50, 0, 1}, {99, 0, 1},
		{0, 97, 3}, {10, 99, 1}, // Only the daily allowance can trim a reward.
	} {
		now += 600
		_, err := s.do("HSET", key, "balance", trial.start, "earned_day", now/86400,
			"earned", trial.used, "reading", 600, "active", now)
		must(t, err)
		state, err := s.run(accounts, "reading", now, "reader")
		must(t, err)
		if state != "ready" {
			t.Fatalf("balance %d: %s", trial.start, state)
		}
		got, err := s.run(accounts, "visit", now, "reader", now)
		must(t, err)
		if want := fmt.Sprintf("%d:%d:%d:0", trial.start+trial.want, trial.want, i+2); got != want {
			t.Errorf("balance %d, earned %d today: got %s, want %s", trial.start, trial.used, got, want)
		}
	}
}

func TestMiningLimit(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	_, err := s.run(accounts, "register", now, "reader", digest(token()), token(), "local", "local", 192)
	must(t, err)
	key := s.prefix + "u:reader"
	_, err = s.do("HSET", key, "balance", 99, "reading", 600)
	must(t, err)
	state, err := s.run(accounts, "reading", now+600, "reader")
	must(t, err)
	if state != "ready" {
		t.Fatal("mining should be active at 99")
	}
	// A transfer can arrive while a valid proof is being computed.
	_, err = s.do("HINCRBY", key, "balance", 1)
	must(t, err)
	_, err = s.run(accounts, "visit", now+601, "reader", now+600)
	refused(t, err)
	balance(t, s, "reader", 100)
	state, err = s.run(accounts, "reading", now+1200, "reader")
	must(t, err)
	if state != "full" {
		t.Fatal("mining should pause at 100")
	}
	_, err = s.do("HINCRBY", key, "balance", -1)
	must(t, err)
	state, err = s.run(accounts, "reading", now+1200, "reader")
	must(t, err)
	if state != "ready" {
		t.Fatal("mining did not resume after spending")
	}
	result, err := s.run(accounts, "visit", now+1200, "reader", now+1200)
	must(t, err)
	if result != "100:1:2:0" {
		t.Fatalf("expected a final one-point reward, got %q", result)
	}
	balance(t, s, "reader", 100)
}

func TestMiningAwardWithHold(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "reader")
	key := s.prefix + "u:reader"
	_, err := s.do("HSET", key, "balance", 47, "reading", 600)
	must(t, err)
	_, err = s.run(communities, "propose", now, "reader", "music", 2)
	must(t, err)
	state, err := s.run(accounts, "reading", now+600, "reader")
	must(t, err)
	if state != "ready" {
		t.Fatal("expected a mining challenge")
	}
	// A transfer during the proof takes the total to 50. Only 42 are
	// spendable, but the 8 held for the proposal count toward the tier.
	_, err = s.do("HINCRBY", key, "balance", 3)
	must(t, err)
	result, err := s.run(accounts, "visit", now+601, "reader", now+600)
	must(t, err)
	if result != "43:1:3:8" {
		t.Fatalf("expected a one-point reward, got %q", result)
	}
	checkFunds(t, s, "reader", 43, 8)
}

func TestMiningWithPendingVotes(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "author")
	founder(t, s, "reader")
	post := &item{content: content{Title: "Story"}}
	_, err := s.insert(post, "author", "", "", now)
	must(t, err)
	reply := &item{Root: post.ID, Parent: post.ID, content: content{Text: "Reply"}}
	_, err = s.insert(reply, "author", "", "", now)
	must(t, err)
	_, err = s.do("HSET", s.prefix+"u:reader", "balance", 100, "reading", 600)
	must(t, err)

	// Undoing one vote leaves the other charge refundable. Neither
	// should allow a reader at the cap to start a proof.
	now += 600
	_, err = s.run(votes, "down", now, "reader", post.ID, 3)
	must(t, err)
	_, err = s.run(votes, "up", now, "reader", reply.ID)
	must(t, err)
	_, err = s.run(votes, "undo", now+1, "reader", post.ID)
	must(t, err)
	balance(t, s, "reader", 98)
	state, err := s.run(accounts, "reading", now+2, "reader")
	must(t, err)
	if state != "full" {
		t.Fatal("a refundable vote bypassed the mining cap")
	}
	_, err = s.run(votes, "settle", now+60)
	must(t, err)
	state, err = s.run(accounts, "reading", now+61, "reader")
	must(t, err)
	if state != "ready" {
		t.Fatal("mining did not resume after settlement")
	}
}

func TestNewAccountPrivileges(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	_, err := s.run(accounts, "register", now, "member", digest(token()), token(), "local", "local", 192)
	must(t, err)
	post := &item{content: content{Title: "Fresh story"}}
	_, err = s.insert(post, "writer", "", "", now)
	must(t, err)
	_, err = s.run(votes, "down", now, "member", post.ID, 3)
	must(t, err)
	_, err = s.insert(&item{Author: "ghost-abc", content: content{Title: "A first post"}}, "member", "", "", now)
	must(t, err)
	_, err = s.run(communities, "propose", now, "writer", "demo", 2)
	must(t, err)
	_, err = s.run(communities, "back", now, "member", "demo", 2)
	must(t, err)
	// Simulate the end of each cooldown, without waiting in the test.
	for i := 0; i < 3; i++ {
		if i > 0 {
			_, err = s.do("DEL", s.prefix+"cool:comment:member")
			must(t, err)
		}
		_, err = s.insert(&item{Root: post.ID, Parent: post.ID, content: content{Text: "Reply"}}, "member", "", "", now)
		must(t, err)
	}
	balance(t, s, "member", 16)
}

// The balance can be far below 100 even when the daily allowance is gone.
func TestSharedDailyEarnings(t *testing.T) {
	s := testStore(t)
	now := (time.Now().Unix()/86400 + 1) * 86400
	writer := "writer"
	_, err := s.run(accounts, "register", now, writer, digest(token()), token(), "local", "local", 192)
	must(t, err)
	founder(t, s, "reader")
	founder(t, s, "other")
	story := &item{content: content{Title: "Story"}}
	_, err = s.insert(story, writer, "", "", now)
	must(t, err)
	reply := &item{Root: story.ID, Parent: story.ID, content: content{Text: "Reply"}}
	_, err = s.insert(reply, writer, "", "", now)
	must(t, err)
	key := s.prefix + "u:" + writer
	_, err = s.do("HSET", key, "earned_day", now/86400, "earned", 96, "reading", 600)
	must(t, err)
	run := func(sc *redis.Script, args ...any) string {
		t.Helper()
		result, err := s.run(sc, args...)
		must(t, err)
		return result
	}
	if run(accounts, "reading", now+600, writer) != "ready" {
		t.Fatal("expected a challenge")
	}
	// Two upvotes arrive while the browser is solving the puzzle.
	run(votes, "up", now+541, "reader", story.ID)
	run(votes, "up", now+541, "reader", reply.ID)
	run(votes, "settle", now+601)
	if got := run(accounts, "visit", now+602, writer, now+600); got != "41:2:6:0" {
		t.Fatalf("expected the final two points of today's allowance, got %s", got)
	}
	// Simulated time has passed the story cooldown. Redis uses wall time.
	_, err = s.do("DEL", s.prefix+"cool:story:"+writer)
	must(t, err)
	_, err = s.insert(&item{Author: "ghost-abc", content: content{Title: "Another story"}}, writer, "", "", now+603)
	must(t, err)
	if run(accounts, "reading", now+1203, writer) != "full" {
		t.Fatal("spending reopened the daily allowance")
	}
	run(votes, "up", now+1204, "other", story.ID)
	run(votes, "settle", now+1264)
	it, err := s.get(story.ID, "")
	must(t, err)
	paid, err := redis.Int(s.do("HGET", s.prefix+"i:"+num(story.ID), "paid"))
	must(t, err)
	if it.Score != 2 || paid != 1 {
		t.Fatalf("score %d, paid %d", it.Score, paid)
	}
	balance(t, s, writer, 29)

	// Returned holds, undo and a founder transfer must still work at 100.
	run(communities, "propose", now+1300, writer, "music", 2)
	run(communities, "withdraw", now+1301, writer, "music")
	other := &item{content: content{Title: "Another"}}
	_, err = s.insert(other, "other", "", "", now+1302)
	must(t, err)
	run(votes, "up", now+1303, writer, other.ID)
	run(votes, "undo", now+1304, writer, other.ID)
	run(accounts, "send", now+1305, "reader", writer, 10, token())
	balance(t, s, writer, 38)
	q := authorRequest(t, s, writer, now+1306)
	if q.EarnedToday() != 100 || !q.DailyLimitReached() {
		t.Fatal("incorrect daily total")
	}

	// A vote cast before midnight pays on the day it settles.
	midnight := now + 86400
	run(votes, "up", midnight-30, "other", reply.ID)
	run(votes, "settle", midnight+30)
	balance(t, s, writer, 39)
	q = authorRequest(t, s, writer, midnight+31)
	if q.EarnedToday() != 1 || q.DailyLimitReached() {
		t.Fatal("daily allowance did not reset")
	}
	_, err = s.do("HSET", key, "reading", 600)
	must(t, err)
	if run(accounts, "reading", midnight+32, writer) != "ready" {
		t.Fatal("mining still paused after midnight")
	}
}

func TestDailyLimitDuringProof(t *testing.T) {
	s := testStore(t)
	now := (time.Now().Unix()/86400 + 1) * 86400
	founder(t, s, "writer")
	founder(t, s, "reader")
	story := &item{content: content{Title: "Story"}}
	_, err := s.insert(story, "writer", "", "", now)
	must(t, err)
	_, err = s.do("HSET", s.prefix+"u:writer", "balance", 15, "earned_day", now/86400, "earned", 99, "reading", 600)
	must(t, err)
	_, err = s.run(votes, "up", now+541, "reader", story.ID)
	must(t, err)
	state, err := s.run(accounts, "reading", now+600, "writer")
	must(t, err)
	if state != "ready" {
		t.Fatal(state)
	}
	_, err = s.run(votes, "settle", now+601)
	must(t, err)
	_, err = s.run(accounts, "visit", now+602, "writer", now+600)
	refused(t, err)
	balance(t, s, "writer", 16)
	q := authorRequest(t, s, "writer", now+603)
	if q.EarnedToday() != 100 || len(history(t, q)) != 3 {
		t.Fatal("unexpected credit or receipt after cap")
	}
}

func TestEarningsUpgrade(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	day := now / 86400
	for i := range 9 {
		founder(t, s, fmt.Sprintf("reader%d", i))
	}
	for _, name := range []string{"reader0", "reader8"} {
		_, err := s.do("LPUSH", s.prefix+"transactions:"+name,
			"2:"+num(now-86400)+":5:5:mined:",
			"3:"+num(now)+":5:10:mined:",
			"4:"+num(now)+":1:11:reward:2",
			"5:"+num(now)+":2:13:undo:1",
			"6:"+num(now)+":12:25:received:reader1")
		must(t, err)
	}
	cursor, err := s.run(earningsUpgrade, day)
	must(t, err)
	if cursor == "done" {
		t.Fatal("expected resumable upgrade")
	}
	must(t, s.upgrade(earningsUpgrade, day))
	for _, name := range []string{"reader0", "reader8"} {
		q := authorRequest(t, s, name, now)
		if q.EarnedToday() != 6 || q.User.Balance != 4096 {
			t.Fatal("incorrect earnings reconstruction")
		}
	}
	_, err = s.do("DEL", s.prefix+"transactions:reader0")
	must(t, err)
	must(t, s.upgrade(earningsUpgrade, day))
	if authorRequest(t, s, "reader0", now).EarnedToday() != 6 {
		t.Fatal("restart lost daily earnings")
	}
}
