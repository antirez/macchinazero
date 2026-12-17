package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

// Start an isolated server on a private socket. Tests never connect to the
// operator's configured Redis instance or use FLUSHDB.
func testRedis(t testing.TB) string {
	t.Helper()
	bin := os.Getenv("REDIS_SERVER")
	if bin == "" {
		bin = "redis-server"
	}
	if _, err := exec.LookPath(bin); err != nil {
		t.Fatalf("set REDIS_SERVER to run integration tests: %v", err)
	}
	dir, err := os.MkdirTemp("/tmp", "mz-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "r.sock")
	cmd := exec.Command(bin, "--port", "0", "--unixsocket", socket, "--save", "", "--appendonly", "no", "--dir", dir)
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	for i := 0; i < 200; i++ {
		conn, err := net.DialTimeout("unix", socket, 20*time.Millisecond)
		if err == nil {
			conn.Close()
			return socket
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("Redis did not start")
	return ""
}

func testStore(t testing.TB) *store {
	t.Helper()
	db, err := openStore("test:", testRedis(t), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.close)
	return db
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func refused(t *testing.T, err error) {
	t.Helper()
	var p *problem
	if !errors.As(err, &p) {
		t.Fatalf("expected application refusal, got %v", err)
	}
}

func founder(t testing.TB, s *store, name string) string {
	t.Helper()
	key, err := s.createFounder(name)
	must(t, err)
	return key
}

func balance(t *testing.T, s *store, name string, want int64) {
	t.Helper()
	user, err := s.lookup(name)
	must(t, err)
	if user.Balance != want {
		t.Fatalf("%s balance = %d, want %d", name, user.Balance, want)
	}
}

func TestCommentReactions(t *testing.T) {
	s := testStore(t)
	endWelcomeGifts(t, s)
	now := time.Now().Unix()
	founder(t, s, "writer")
	founder(t, s, "other")
	_, err := s.run(accounts, "register", now, "reader", digest(token()), token(), "network", "network", 192)
	must(t, err)
	story := &item{content: content{Title: "Open thread"}}
	_, err = s.insert(story, "writer", "", "", now)
	must(t, err)
	comment := &item{Root: story.ID, Parent: story.ID, content: content{Text: "Hello"}}
	_, err = s.insert(comment, "writer", "", "", now)
	must(t, err)

	for _, op := range []string{"heart", "idea", "star", "score"} {
		_, err := s.run(votes, op, now, "reader", comment.ID)
		refused(t, err)
	}
	for _, user := range []string{"writer", "unknown"} {
		_, err := s.run(votes, "love", now, user, comment.ID)
		refused(t, err)
	}
	for _, step := range []struct {
		op     string
		weight float64
	}{{"love", 0.25}, {"fun", 0.25}, {"insightful", 0.25}, {"thanks", 0.25}, {"wtf", 0}, {"sad", 0}} {
		op := step.op
		_, err = s.run(votes, op, now, "reader", story.ID)
		refused(t, err)
		_, err = s.run(votes, op, now, "reader", comment.ID)
		must(t, err)
		got, err := s.get(comment.ID, "reader")
		must(t, err)
		if got.ReactionCount() != 1 || got.Reaction != op || got.SelectedReaction().Count != 1 ||
			got.Score != 0 || got.Vote != "" || got.Reports != 0 {
			t.Fatalf("unexpected result for %q: %+v", op, got)
		}
		if got.commentRank(now) != (1+step.weight)/math.Pow(24, 1.2) {
			t.Fatalf("wrong ranking weight after switching to %q", op)
		}
		balance(t, s, "reader", 0)
		balance(t, s, "writer", 4091)
	}
	// Removing a reaction must leave another reader's identical choice intact.
	for _, user := range []string{"other", "reader"} {
		_, err = s.run(votes, "sad", now, user, comment.ID)
		must(t, err)
	}
	got, err := s.get(comment.ID, "reader")
	must(t, err)
	if got.Reaction != "" || got.Sad != 1 || got.ReactionCount() != 1 {
		t.Fatal("removing one reader's selection changed another's")
	}
	_, err = s.run(votes, "love", now+14*86400, "reader", comment.ID)
	refused(t, err)
	due, err := s.run(votes, "settle", now+60)
	must(t, err)
	if due != "0" {
		t.Fatal("a reaction scheduled a payment")
	}
	balance(t, s, "reader", 0)
	balance(t, s, "other", 4096)
	balance(t, s, "writer", 4091)
}

func TestConcurrentVoteUndoSettlement(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	founder(t, s, "reader")
	story := &item{content: content{Title: "A story"}}
	_, err := s.insert(story, "writer", "", "", now)
	must(t, err)
	_, err = s.run(votes, "up", now, "writer", story.ID)
	refused(t, err)
	var won atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.run(votes, "up", now, "reader", story.ID)
			if err == nil {
				won.Add(1)
			} else {
				refused(t, err)
			}
		}()
	}
	wg.Wait()
	if won.Load() != 1 {
		t.Fatal("duplicate vote committed")
	}
	balance(t, s, "reader", 4094)
	balance(t, s, "writer", 4092)
	_, err = s.run(votes, "undo", now+59, "reader", story.ID)
	must(t, err)
	balance(t, s, "reader", 4096)
	_, err = s.run(votes, "settle", now+60)
	must(t, err)
	balance(t, s, "writer", 4092)
	_, err = s.run(votes, "up", now+60, "reader", story.ID)
	refused(t, err)
	_, err = s.do("DEL", s.prefix+"undo:"+num(story.ID)+":reader:up")
	must(t, err)
	_, err = s.run(votes, "up", now+120, "reader", story.ID)
	must(t, err)
	_, err = s.run(votes, "undo", now+180, "reader", story.ID)
	refused(t, err)
	for i := 0; i < 2; i++ {
		_, err = s.run(votes, "settle", now+180)
		must(t, err)
	}
	_, err = s.run(votes, "undo", now+179, "reader", story.ID)
	refused(t, err)
	balance(t, s, "writer", 4093)
	it, err := s.get(story.ID, "reader")
	must(t, err)
	if it.Score != 1 || it.Vote != "up" {
		t.Fatalf("vote state: %+v", it)
	}
}

func TestStreetcredAndSubscriptions(t *testing.T) {
	s := testStore(t)
	endWelcomeGifts(t, s)
	now := time.Now().Unix()
	for _, name := range []string{"ada", "bob", "charlie"} {
		founder(t, s, name)
	}
	_, err := s.run(accounts, "register", now, "dana", digest(token()), "once", "network", "network", 192)
	must(t, err)
	balance(t, s, "dana", 0)
	_, err = s.run(accounts, "visit", now, "dana", now)
	refused(t, err)
	_, err = s.run(accounts, "register", now, "other", digest(token()), "once", "network", "network", 192)
	refused(t, err)
	for i := int64(0); i <= 600; i += 30 {
		state, err := s.run(accounts, "reading", now+i, "dana")
		must(t, err)
		if (state == "ready") != (i == 600) {
			t.Fatalf("challenge at %d: %s", i, state)
		}
		same, err := s.run(accounts, "reading", now+i, "dana")
		must(t, err)
		if same != "wait" {
			t.Fatal("parallel tab issued work")
		}
	}
	_, err = s.run(accounts, "visit", now+600, "dana", now+600)
	must(t, err)
	_, err = s.run(accounts, "visit", now+1200, "dana", now+600)
	refused(t, err)
	balance(t, s, "dana", 5)
	_, err = s.run(accounts, "send", now, "ada", "dana", 11, "nonce")
	must(t, err)
	_, err = s.run(accounts, "send", now, "ada", "dana", 11, "nonce")
	refused(t, err)
	balance(t, s, "ada", 4085)
	balance(t, s, "dana", 14)
	_, err = s.run(accounts, "visit", now+1200, "dana", now+1200)
	refused(t, err)
	_, err = s.run(communities, "propose", now, "dana", "linux", 2)
	must(t, err)
	balance(t, s, "dana", 6)
	for i, name := range []string{"ada", "bob", "charlie"} {
		op := "back"
		if i == 0 {
			op = "propose"
		}
		state, err := s.run(communities, op, now, name, "apple", 2)
		must(t, err)
		if (state == "open") != (i == 2) {
			t.Fatal("incorrect quorum")
		}
		_, err = s.run(communities, "back", now, name, "apple", 3)
		refused(t, err)
	}
	founders, err := redis.Strings(s.do("LRANGE", s.prefix+"founders:apple", 0, -1))
	must(t, err)
	if strings.Join(founders, ",") != "ada,bob,charlie" {
		t.Fatalf("founders: %v", founders)
	}
	balance(t, s, "ada", 4077)
	balance(t, s, "bob", 4088)
	balance(t, s, "charlie", 4088)
	for i := 0; i < 28; i++ {
		it := &item{Sub: "apple", content: content{Title: fmt.Sprintf("Story %d", i)}}
		_, err := s.insert(it, "ada", "", "", now)
		must(t, err)
	}
	_, err = s.run(communities, "subscribe", now, "dana", "apple")
	must(t, err)
	a, err := newApp(s, "https://example.test")
	must(t, err)
	p := &page{request: &request{app: a, r: httptest.NewRequest("GET", "/following", nil), User: &account{Name: "dana"}}}
	must(t, p.subscriptions())
	must(t, p.following())
	if !p.Follows("apple") || len(p.Items) != 25 || p.Next == "" || p.Items[0].ID != 28 {
		t.Fatal("following first page")
	}
	p.r = httptest.NewRequest("GET", p.Next, nil)
	must(t, p.following())
	if len(p.Items) != 3 || p.Items[2].ID != 1 {
		t.Fatal("following cursor missed an item")
	}
	_, err = s.run(communities, "unsubscribe", now, "dana", "apple")
	must(t, err)
	must(t, p.subscriptions())
	if p.Follows("apple") {
		t.Fatal("unsubscribe failed")
	}
}

func TestEarlyStorySubmission(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	for _, tc := range []struct {
		name        string
		age, amount int64
		allowed     bool
	}{
		{"newbie", 0, 0, false},
		{"short", 86399, 3, false},
		{"funded", 0, 4, true},
		{"regular", 86400, 4, true},
		{"grantee", 1, 4096, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := s.run(accounts, "register", now-tc.age, tc.name, digest(token()), token(), "network", "network", 192)
			must(t, err)
			_, err = s.do("HSET", s.prefix+"u:"+tc.name, "balance", tc.amount)
			must(t, err)
			user, err := s.lookup(tc.name)
			must(t, err)
			a, err := newApp(s, "https://example.test")
			must(t, err)
			w := httptest.NewRecorder()
			q := &request{app: a, User: user, Now: now, w: w, r: httptest.NewRequest("GET", "/submit", nil)}
			must(t, q.read("/submit"))
			// A low balance must not lock a member out of a saved draft.
			doc := w.Body.String()
			if w.Code != 200 || !strings.Contains(doc, `id="resume-draft"`) ||
				!strings.Contains(doc, `data-story-button`) ||
				strings.Contains(doc, `data-story-button disabled`) == tc.allowed ||
				strings.Contains(doc, `name="lookup" value="find"`) != (tc.amount < 2) ||
				strings.Contains(doc, `name="lookup" value="upvote"`) != (tc.amount >= 2 && tc.amount < 4) ||
				strings.Contains(doc, `value="anonymous" disabled`) != (tc.amount < 12) {
				t.Fatal("submission buttons disagree with eligibility")
			}
			state, err := s.insert(&item{content: content{Title: "Example"}}, tc.name, "", "", now)
			if !tc.allowed {
				refused(t, err)
				balance(t, s, tc.name, tc.amount)
				return
			}
			must(t, err)
			if state != "live" || user.Founder || user.Mod {
				t.Fatal("funded story held or user privileges changed")
			}
			_, err = s.insert(&item{}, tc.name, "", "", now+1)
			refused(t, err)
			_, err = s.run(accounts, "send", now, tc.name, "newbie", 2, token())
			refused(t, err)
			balance(t, s, tc.name, tc.amount-4)
		})
	}
}

func TestGrantAndVoteCredits(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "editor")
	_, err := s.run(accounts, "register", now-7200, "reader", digest(token()), token(), "network", "network", 192)
	must(t, err)
	key := s.prefix + "u:reader"
	_, err = s.do("HSET", key, "balance", 4096)
	must(t, err)
	story := &item{content: content{Title: "An early story"}}
	_, err = s.insert(story, "reader", "", "", now)
	must(t, err)
	_, err = s.run(votes, "up", now, "editor", story.ID)
	must(t, err)
	_, err = s.run(votes, "settle", now+60)
	must(t, err)
	balance(t, s, "reader", 4092)
	for _, amount := range []int{4138, 4096, 256, 255} {
		it := &item{content: content{Title: "Another story"}}
		_, err = s.insert(it, "editor", "", "", now)
		must(t, err)
		_, err = s.do("HSET", key, "balance", amount)
		must(t, err)
		_, err = s.run(votes, "up", now, "reader", it.ID)
		must(t, err)
		_, err = s.run(votes, "undo", now+1, "reader", it.ID)
		must(t, err)
		balance(t, s, "reader", int64(amount))
	}
}

func TestModerationAndAnonymity(t *testing.T) {
	s := testStore(t)
	endWelcomeGifts(t, s)
	now := time.Now().Unix()
	founder(t, s, "moderator")
	_, err := s.run(accounts, "register", now, "member", digest(token()), "unique", "network", "network", 192)
	must(t, err)
	root := &item{content: content{Title: "Go and Redis"}}
	_, err = s.insert(root, "moderator", "dup", "", now)
	must(t, err)
	for _, name := range []string{"moderator", "member"} {
		result, err := s.insert(&item{}, name, "dup", "", now)
		must(t, err)
		if result != "duplicate:"+num(root.ID) {
			t.Fatal("self-posts and members with no credit should still reach the original")
		}
	}
	balance(t, s, "moderator", 4092)
	balance(t, s, "member", 0)
	c := &item{Root: root.ID, Parent: root.ID, content: content{Text: "<script>alert(1)</script>"}}
	_, err = s.insert(c, "member", "", "", now)
	refused(t, err)
	_, err = s.run(accounts, "send", now, "moderator", "member", 5, "gift")
	must(t, err)
	state, err := s.insert(c, "member", "", "", now)
	must(t, err)
	if state != "live" {
		t.Fatal("first comment was held")
	}
	_, err = s.run(moderate, "remove", now, "member", c.ID, "")
	refused(t, err)
	_, err = s.run(moderate, "report", now, "member", c.ID, 1, true)
	refused(t, err)
	_, err = s.run(moderate, "report", now, "moderator", c.ID, 1, true)
	must(t, err)
	calls := 0
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		fmt.Fprint(w, `{"choices":[{"message":{"content":" ok\n"}}]}`)
	}))
	defer mock.Close()
	a := &app{store: s, Reports: 1, model: &moderator{endpoint: mock.URL, client: *mock.Client()}}
	must(t, a.screen(context.Background()))
	got, err := s.get(c.ID, "")
	must(t, err)
	if got.Status != "live" || got.Review != "ok" || calls != 1 {
		t.Fatal("model should only label")
	}
	if got.Time != now || got.Seq != 2 {
		t.Fatal("review changed the publication time")
	}
	balance(t, s, "member", 3)
	alias := &item{Author: "ghost-abc", content: content{Title: "Anonymous post"}}
	_, err = s.insert(alias, "moderator", "", "", now)
	must(t, err)
	values, err := redis.Strings(s.do("HGETALL", s.prefix+"i:"+num(alias.ID)))
	must(t, err)
	if strings.Contains(strings.Join(values, " "), "moderator") {
		t.Fatal("identity stored with anonymous submission")
	}
	_, err = s.run(votes, "up", now+3601, "member", alias.ID)
	must(t, err)
	n, err := s.run(votes, "settle", now+3700)
	must(t, err)
	got, err = s.get(alias.ID, "")
	must(t, err)
	if n != "1" || got.Score != 1 {
		t.Fatal("anonymous upvote did not settle")
	}
	exists, err := redis.Bool(s.do("EXISTS", s.prefix+"u:"+alias.Author))
	must(t, err)
	if exists {
		t.Fatal("anonymous upvote paid out")
	}
}

func TestSharding(t *testing.T) {
	primary, cold := testRedis(t), testRedis(t)
	db, err := openStore("range:", primary, "2="+cold)
	must(t, err)
	defer db.close()
	founder(t, db, "founder")
	items := []*item{{content: content{Title: "First"}}, {content: content{Title: "Second"}}, {Root: 1, Parent: 1, content: content{Text: "Still on first"}}}
	for _, it := range items {
		_, err = db.insert(it, "founder", "", "", time.Now().Unix())
		must(t, err)
	}
	loaded, err := db.items([]int64{2, 3, 1}, "")
	must(t, err)
	if loaded[0].Title != "Second" || loaded[1].Text != "Still on first" || loaded[2].Title != "First" {
		t.Fatal("mixed shard read")
	}
	d, _, _ := db.location(loaded[1])
	if d != db.shards[0] {
		t.Fatal("reply split from its thread")
	}
}

func TestPublishBoundary(t *testing.T) {
	db := testStore(t)
	endWelcomeGifts(t, db)
	now := time.Now().Unix()
	founder(t, db, "founder")
	for i := 0; i < 8; i++ {
		_, err := db.run(accounts, "register", now-90000, fmt.Sprintf("reader%d", i), digest(token()), token(), "network", "network", 192)
		must(t, err)
	}
	for _, name := range []string{"reader0", "reader1"} {
		_, err := db.run(accounts, "send", now, "founder", name, 9, token())
		must(t, err)
	}
	_, err := db.run(accounts, "register", now-90000, "reader9", digest(token()), token(), "network", "network", 192)
	refused(t, err)
	// An attacker who predicts the next ID cannot turn a comment into a story.
	_, err = db.insert(&item{Root: 1, Parent: 1}, "reader0", "", "", now)
	refused(t, err)
	balance(t, db, "reader0", 8)

	// The first submission reserves the URL. Concurrent retries can
	// charge at most one upvote and must not leave unpublished bodies.
	it := &item{content: content{Title: "Example", URL: "https://example.test/"}}
	_, err = db.insert(it, "reader0", "same-link", "", now)
	must(t, err)
	var retries [8]item
	var charged atomic.Int32
	var wg sync.WaitGroup
	for i := range retries {
		wg.Go(func() {
			retries[i].content = it.content
			got, err := db.insert(&retries[i], "reader1", "same-link", "", now)
			if got == "duplicate:"+num(it.ID)+":up" {
				charged.Add(1)
			} else if err != nil || got != "duplicate:"+num(it.ID) {
				t.Errorf("duplicate returned %q, %v", got, err)
			}
		})
	}
	wg.Wait()
	if charged.Load() != 1 {
		t.Fatal("exactly one retry must acknowledge a paid vote")
	}
	for i := range retries {
		checkBodyGone(t, db, &retries[i])
	}
	balance(t, db, "reader0", 4)
	balance(t, db, "reader1", 6)
	_, err = db.run(votes, "up", now, "reader1", it.ID)
	refused(t, err)
	_, err = db.run(votes, "undo", now+1, "reader1", it.ID)
	must(t, err)
	balance(t, db, "reader1", 8)
	_, err = db.insert(&item{content: it.content}, "reader1", "same-link", "", now+2)
	must(t, err)
	balance(t, db, "reader1", 8)
	// The duplicate didn't start a story cooldown.
	_, err = db.insert(&item{content: content{Title: "A different story"}}, "reader1", "", "", now+3)
	must(t, err)
}

func TestKeyRotation(t *testing.T) {
	db := testStore(t)
	key := founder(t, db, "member")
	a, err := newApp(db, "https://example.test")
	must(t, err)
	w := httptest.NewRecorder()
	q := &request{app: a, w: w, Now: time.Now().Unix()}
	must(t, q.login("member", key))
	sid := w.Result().Cookies()[0].Value
	_, err = db.run(accounts, "rotate", q.Now, "member", digest(key), digest(token()))
	must(t, err)
	u, err := db.session(sid)
	must(t, err)
	if u != nil {
		t.Fatal("old session survived key rotation")
	}
	refused(t, q.login("member", key))
}

func TestDemo(t *testing.T) {
	db, err := openStore("mzdemo:", testRedis(t), "")
	must(t, err)
	defer db.close()
	must(t, db.seed())
	must(t, db.seed())
	ids, err := redis.Int64s(db.do("ZREVRANGE", db.prefix+"new", 0, -1))
	must(t, err)
	stories, err := db.items(ids, "")
	must(t, err)
	if len(stories) != 7 {
		t.Fatalf("demo seeded %d Home stories", len(stories))
	}
	for i, it := range stories {
		if i > 0 && it.Time > stories[i-1].Time {
			t.Fatal("New is out of order")
		}
	}
	ids, err = redis.Int64s(db.do("ZRANGE", db.prefix+"comments", 0, -1))
	must(t, err)
	comments, err := db.items(ids, "operator")
	must(t, err)
	var empty, allReactions bool
	for _, comment := range comments {
		if comment.Reaction != "" {
			t.Fatal("demo should leave the operator free to react")
		}
		if comment.ReactionCount() == 0 {
			empty = true
			continue
		}
		choices, err := redis.StringMap(db.do("HGETALL", db.prefix+"i:"+num(comment.ID)+":reactions"))
		must(t, err)
		if len(choices) != comment.ReactionCount() || choices[comment.Author] != "" {
			t.Fatalf("invalid demo reactions on comment %d", comment.ID)
		}
		var kinds int
		for _, opt := range comment.Reactions() {
			if opt.Count > 0 {
				kinds++
			}
		}
		if kinds == len(comment.Reactions()) {
			allReactions = true
		}
	}
	if !empty || !allReactions {
		t.Fatal("expected Home comments with no reactions and with all reaction types")
	}
}
