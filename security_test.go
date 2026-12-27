package main

import (
	"bytes"
	"context"
	"log"
	"net"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func TestSignupPressure(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	for count, want := range map[int]int{0: 96, 2: 96, 3: 192, 7: 192} {
		if roundsFor("join", count) != want || roundsFor("visit", count) != 6 {
			t.Fatalf("wrong difficulty after %d registrations", count)
		}
	}
	_, err := s.do("SET", s.prefix+"joins:"+num(now/3600), 256)
	must(t, err)
	a, err := newApp(s, "https://example.test")
	must(t, err)
	w := httptest.NewRecorder()
	a.ServeHTTP(w, httptest.NewRequest("GET", a.origin+"/join", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "data-rounds=\"96\"") {
		t.Fatal("traffic on other networks changed the signup cost")
	}
	req := httptest.NewRequest("GET", a.origin+"/join", nil)
	req.RemoteAddr = "192.0.2.1:1010"
	q := &request{app: a, ip: net.ParseIP("192.0.2.1"), Now: now, CSRF: token(), r: req}
	for i := range 3 {
		_, err = s.run(accounts, "register", now, "busy"+num(int64(i)), digest(token()), token(), q.signupNetwork(), "busy", 96)
		must(t, err)
	}
	end := httptest.NewRecorder()
	q.w = end
	must(t, q.read("/join"))
	if !strings.Contains(end.Body.String(), "data-rounds=\"192\"") {
		t.Fatal("busy network did not receive the higher cost")
	}
	// A solved base puzzle, even one already on the save-key screen,
	// must be checked against the current price in the commit script.
	q.w = httptest.NewRecorder()
	must(t, q.offerKey("join", "late", "mz_"+token(), digest(token())+":96"))
	_, cheap := offeredKey(t, q)
	refused(t, q.post("/join/confirm", cheap))
	_, err = s.lookup("late")
	refused(t, err)
	must(t, q.offerKey("join", "late", "mz_"+token(), digest(token())+":192"))
	_, costly := offeredKey(t, q)
	must(t, q.post("/join/confirm", costly))
	_, err = s.do("SET", s.prefix+"welcome:count", 0)
	must(t, err)
	ch := s.puzzle("join", "guest", now, 384)
	_, err = s.verify("96"+ch.Ticket[3:], "", "join", "guest", now)
	if err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatal("difficulty was not authenticated")
	}
	for i, delta := range []int64{0, 0, 1, 3600, 86399, 86400} {
		name := "member" + num(int64(i))
		_, err = s.run(accounts, "register", now+delta, name, digest(token()), token(), num(delta/3600), "shared", 96)
		must(t, err)
		want := int64(42)
		if i == 3 || i == 4 {
			want = 0
		}
		balance(t, s, name, want)
	}
	gifts, err := redis.Int(s.do("GET", s.prefix+"welcome:count"))
	must(t, err)
	if gifts != 4 {
		t.Fatal("incorrect number of gifts", gifts)
	}
	for _, name := range []string{"ADMIN", "Mo_derator", "staff", "support", "Macchina_Zero"} {
		if !reservedUsername(name) {
			t.Error("unreserved official name", name)
		}
	}
	if reservedUsername("modena") {
		t.Error("reserved a normal name")
	}
}

func TestBoundedSessions(t *testing.T) {
	s := testStore(t)
	founder(t, s, "reader")
	u, err := s.lookup("reader")
	must(t, err)
	a, err := newApp(s, "https://example.test")
	must(t, err)
	const n = 32
	var wg sync.WaitGroup
	ids := make(chan string, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := httptest.NewRecorder()
			q := &request{app: a, w: w}
			if err := q.startSession(u); err != nil {
				t.Error(err)
				return
			}
			ids <- w.Result().Cookies()[0].Value
		}()
	}
	wg.Wait()
	close(ids)
	alive := 0
	var sid string
	for id := range ids {
		got, err := s.session(id)
		must(t, err)
		if got != nil {
			alive++
			sid = id
		}
	}
	if alive != 8 {
		t.Fatalf("%d valid sessions after concurrent logins", alive)
	}
	_, err = s.run(sessions, "logout", "reader", digest(sid))
	must(t, err)
	got, err := s.session(sid)
	must(t, err)
	count, err := redis.Int(s.do("ZCARD", s.prefix+"sessions:reader"))
	must(t, err)
	if got != nil || count != 7 {
		t.Fatal("logout did not remove both records")
	}
	_, err = s.run(accounts, "rotate", time.Now().Unix(), "reader", u.keyHash, digest(token()))
	must(t, err)
	q := &request{app: a, w: httptest.NewRecorder()}
	refused(t, q.startSession(u))
}

func TestDeferredScores(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	founder(t, s, "voter")
	post := &item{content: content{Title: "Voting"}}
	_, err := s.insert(post, "writer", "", "", now)
	must(t, err)
	check := func(public, private int) {
		t.Helper()
		for who, want := range map[string]int{"": public, "writer": public, "voter": private} {
			it, err := s.get(post.ID, who)
			must(t, err)
			if it.Score != want || !it.Mod {
				t.Fatalf("viewer %q score %d, want %d, moderator %t", who, it.Score, want, it.Mod)
			}
		}
		rank, err := redis.Float64(s.do("ZSCORE", s.prefix+"top", post.ID))
		must(t, err)
		if (public == 0 && rank != float64(now)) || (public < 0 && rank >= float64(now)) {
			t.Fatalf("public score %d, rank %v", public, rank)
		}
	}
	for i, op := range []string{"up", "down", "up", "down"} {
		at := now + int64(i)*180
		// Expire the same-direction cooldown without sleeping through it.
		_, err = s.do("DEL", s.prefix+"undo:1:voter:"+op)
		must(t, err)
		_, err = s.run(votes, op, at, "voter", post.ID, 3)
		must(t, err)
		want := 1
		if op == "down" {
			want = -1
		}
		check(0, want)
		_, err = s.run(votes, "settle", at+59)
		must(t, err)
		check(0, want)
		if i == 3 {
			_, err = s.run(votes, "settle", at+60)
			must(t, err)
			check(-1, -1)
			_, err = s.run(votes, "undo", at+59, "voter", post.ID)
			refused(t, err)
			balance(t, s, "voter", 4093)
			break
		}
		_, err = s.run(votes, "undo", at+59, "voter", post.ID)
		must(t, err)
		check(0, 0)
		balance(t, s, "voter", 4096)
		_, err = s.run(votes, op, at+60, "voter", post.ID, 3)
		refused(t, err)
	}
	balance(t, s, "writer", 4092)
	// An older binary already counted this upvote before queuing payment.
	_, err = s.do("HSET", s.prefix+"i:1:votes", "legacy", "up:"+num(now)+":2")
	must(t, err)
	_, err = s.do("ZADD", s.prefix+"due", now+60, "1:legacy")
	must(t, err)
	_, err = s.run(votes, "settle", now+601)
	must(t, err)
	check(-1, -1)
	balance(t, s, "writer", 4093)
}

func TestSharedAddress(t *testing.T) {
	a, err := newApp(testStore(t), "https://example.test")
	must(t, err)
	now := time.Now().Unix()
	ip := net.ParseIP("192.0.2.1")
	source := a.sourceID(ip, now)
	for i := 0; i < 200; i++ {
		for _, path := range []string{"/reading", "/replies/read", "/visit"} {
			if !a.allow(source, httptest.NewRequest("POST", path, nil), now) {
				t.Fatal("shared reader blocked")
			}
		}
	}
	if a.allow(source, httptest.NewRequest("POST", "/reading", nil), now) {
		t.Fatal("no background limit")
	}
	preview := httptest.NewRequest("POST", "/edit/preview", nil)
	for i := 0; i <= 600; i++ {
		if a.allow(source, preview, now) != (i < 600) {
			t.Fatal("wrong preview budget for shared address", i)
		}
	}
	for i := 0; i <= 180; i++ {
		if a.allowReader("reader", "/edit/preview", now) != (i < 180) {
			t.Fatal("wrong preview budget for reader", i)
		}
	}
	for i := 0; i < 46; i++ {
		if a.allow(source, httptest.NewRequest("POST", "/vote", nil), now) != (i < 45) {
			t.Fatal("wrong foreground budget", i)
		}
	}
	for i := 0; i < 61; i++ {
		if a.allowReader("reader", "/reading", now) != (i < 60) {
			t.Fatal("wrong reader budget", i)
		}
	}
	if a.sourceID(ip, now+86400) == source || a.sourceID(net.ParseIP("2001:db8::1"), now) != a.sourceID(net.ParseIP("2001:db8::2"), now) {
		t.Fatal("incorrect source rotation or IPv6 grouping")
	}
	_, err = a.do("SET", a.prefix+"blocked:"+source, 1, "EX", 60)
	must(t, err)
	r := httptest.NewRequest("GET", a.origin+"/login", nil)
	r.RemoteAddr = "192.0.2.1:1234"
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	if w.Code != 429 {
		t.Fatal("temporary block ignored")
	}
}

type slowWriter struct {
	*httptest.ResponseRecorder
	started chan<- struct{}
	resume  <-chan struct{}
}

func (w slowWriter) Write(b []byte) (int, error) {
	w.started <- struct{}{}
	<-w.resume
	return len(b), nil
}

func TestBusyDiscussion(t *testing.T) {
	s := testStore(t)
	founder(t, s, "author")
	now := time.Now().Unix()
	post := &item{content: content{Title: "Busy discussion"}}
	_, err := s.insert(post, "author", "", "", now)
	must(t, err)
	text := strings.Repeat("https://e.test/a \n", 220) + "<script>"
	for i := 0; i < 100; i++ {
		_, err = s.insert(&item{Root: post.ID, Parent: post.ID, content: content{Text: text}}, "author", "", "", now)
		must(t, err)
	}
	a, err := newApp(s, "https://example.test")
	must(t, err)
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		a.ServeHTTP(w, httptest.NewRequest("GET", a.origin+path, nil))
		return w
	}
	start := time.Now()
	w := get(post.Permalink())
	t.Logf("cold render %d bytes in %s", w.Body.Len(), time.Since(start))
	if w.Code != 200 || w.Body.Len() < 256<<10 || a.cache.size != w.Body.Len() || !bytes.Equal(get(post.Permalink()).Body.Bytes(), w.Body.Bytes()) {
		t.Fatal("large guest discussion was not cached")
	}
	if bytes.Count(w.Body.Bytes(), []byte("ugc nofollow")) != 1600 || bytes.Count(w.Body.Bytes(), []byte("&lt;script&gt;")) != 100 {
		t.Fatal("excess links or unsafe output")
	}
	started := make(chan struct{}, cap(a.threads.slots))
	resume := make(chan struct{})
	var wg sync.WaitGroup
	defer func() { close(resume); wg.Wait() }()
	for range cap(a.threads.slots) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a.ServeHTTP(slowWriter{httptest.NewRecorder(), started, resume}, httptest.NewRequest("GET", a.origin+post.Permalink(), nil))
		}()
	}
	timeout := time.After(5 * time.Second)
	for range cap(a.threads.slots) {
		select {
		case <-started:
		case <-timeout:
			t.Fatal("writers did not start")
		}
	}
	start = time.Now()
	busy := get(post.Permalink())
	if busy.Code != 503 || busy.Header().Get("Retry-After") == "" || time.Since(start) < 200*time.Millisecond || get("/login").Code != 200 {
		t.Fatal("discussion saturation should wait briefly and leave login available")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if a.threads.acquire(httptest.NewRequestWithContext(ctx, "GET", post.Permalink(), nil)) || len(a.threads.waiters) != 0 {
		t.Fatal("cancelled waiter leaked a slot")
	}
	done := make(chan int, 1)
	go func() { done <- get(post.Permalink()).Code }()
	for len(a.threads.waiters) == 0 {
		select {
		case <-time.After(time.Millisecond):
		case <-done:
			t.Fatal("request did not wait")
		}
	}
	resume <- struct{}{}
	if <-done != 200 || len(a.threads.waiters) != 0 {
		t.Fatal("queued discussion failed to resume")
	}
}

func TestSourceIsolation(t *testing.T) {
	a, err := newApp(testStore(t), "https://example.test")
	must(t, err)
	now := time.Now().Unix()
	addr := func(ip string) *request { return &request{app: a, ip: net.ParseIP(ip), Now: now} }
	first := addr("2001:db8:101::1")
	for _, tc := range []struct {
		ip   string
		same bool
	}{{"2001:db8:101:ffff::1", true}, {"2001:db8:102::1", false}} {
		other := addr(tc.ip)
		if (first.signupNetwork() == other.signupNetwork()) != tc.same ||
			(a.sourceID(first.ip, now) == a.sourceID(other.ip, now)) != tc.same {
			t.Fatal("incorrect IPv6 /48 grouping")
		}
	}

	var out bytes.Buffer
	defer log.SetOutput(log.Writer())
	log.SetOutput(&out)
	r := httptest.NewRequest("POST", "/join", nil)
	for i := range admissionCap {
		if !a.allow(num(int64(i)), r, now) {
			t.Fatal("unrelated sources shared a bucket")
		}
	}
	// Filling the map must not give whoever did it a counter to drain:
	// sources beyond the cap keep being served, and the map stays at its
	// cap, while saturation is reported without naming any of them.
	for i := range 8 {
		if !a.allow("extra"+num(int64(i)), r, now) {
			t.Fatal("admission map saturation locked out a new source")
		}
	}
	if len(a.limit.sources) != admissionCap {
		t.Fatal("shared counter grew beyond the limit")
	}
	if !strings.Contains(out.String(), "threshold=signups source=overflow") || strings.Contains(out.String(), "extra") {
		t.Fatal("shared counter was not reported, or identified a bystander")
	}
	out.Reset()
	for range 5 {
		a.allow("fresh", r, now+60)
	}
	if !strings.Contains(out.String(), "threshold=signups source=fresh") {
		t.Fatal("missing single-source threshold warning")
	}
}

func TestRepeatedEdits(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	q := authorRequest(t, s, "writer", now)
	_, err := s.insert(&item{content: content{Title: "Original"}}, "writer", "", "", now)
	must(t, err)
	_, err = s.do("SET", s.prefix+"revision", 123)
	must(t, err)
	form := url.Values{"id": {"1"}, "version": {"0"}, "title": {"Original"}}
	must(t, q.post("/edit", form))
	// No per-author quota. A rapid series of saves should invalidate only
	// the affected pages, and only for actual changes.
	const changes = 25
	for i := range changes {
		form.Set("title", "Revision "+num(int64(i)))
		form.Set("version", num(int64(i)))
		must(t, q.post("/edit", form))
		form.Set("version", num(int64(i+1)))
		must(t, q.post("/edit", form))
	}
	form.Set("title", "Outdated edit")
	form.Set("version", "0")
	refused(t, q.post("/edit", form))
	rev, err := redis.Int(s.do("GET", s.prefix+"revision"))
	must(t, err)
	if rev != 123 {
		t.Fatal("an edit invalidated unrelated pages", rev)
	}
	rev, err = redis.Int(s.do("HGET", s.prefix+"i:1", "rev"))
	must(t, err)
	if rev != changes {
		t.Fatal("unchanged or rejected edits invalidated the cache", rev)
	}
	form.Set("version", num(changes))
	form.Set("confirm", "yes")
	must(t, q.post("/delete", form))
}

func TestProposalBudget(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	founder(t, s, "other")
	propose := func(name, sub string) error {
		_, err := s.run(communities, "propose", now, name, sub, 2)
		return err
	}
	for _, sub := range []string{"aa", "bb", "cc"} {
		must(t, propose("writer", sub))
	}
	refused(t, propose("writer", "dd"))
	must(t, propose("other", "dd"))
	for _, sub := range []string{"aa", "bb", "cc"} {
		_, err := s.run(communities, "withdraw", now, "writer", sub)
		must(t, err)
	}
	balance(t, s, "writer", 4096)
	must(t, propose("writer", "ee"))
	must(t, propose("writer", "ff"))
	refused(t, propose("writer", "gg"))
	balance(t, s, "writer", 4080)
	now += 86400
	must(t, propose("writer", "gg"))
}

func TestMissingVoteUndo(t *testing.T) {
	s := testStore(t)
	founder(t, s, "reader")
	q := authorRequest(t, s, "reader", time.Now().Unix())
	form := url.Values{"id": {"12345"}, "action": {"undo"}}
	must(t, q.vote(form))
	if q.w.(*httptest.ResponseRecorder).Code != 303 {
		t.Fatal("stale Undo failed to redirect")
	}
	q.w = httptest.NewRecorder()
	q.r.Header.Set("X-Fragment", "vote")
	must(t, q.vote(form))
	if q.w.(*httptest.ResponseRecorder).Code != 204 {
		t.Fatal("stale inline Undo returned an error")
	}
	balance(t, s, "reader", 4096)
}

func TestVoteMiningBackoff(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	post := &item{content: content{Title: "Activity"}}
	_, err := s.insert(post, "writer", "", "", now)
	must(t, err)
	for _, voter := range []string{"undone", "pending", "paid", "refunded"} {
		_, err := s.run(accounts, "register", now-7*86400, voter, digest(token()), token(), "local", "local", 192)
		must(t, err)
		_, err = s.do("HSET", s.prefix+"u:"+voter, "reading", 600, "balance", 10)
		must(t, err)
	}
	vote := func(op, voter string) {
		t.Helper()
		_, err := s.run(votes, op, now, voter, post.ID, 3)
		must(t, err)
	}
	checkWait := func(voter string, at, want int64) {
		t.Helper()
		state, err := s.run(accounts, "reading", at, voter)
		must(t, err)
		if want > 0 {
			if state != "wait" {
				t.Fatalf("%s vote skipped the return wait", voter)
			}
			at += want
			state, err = s.run(accounts, "reading", at, voter)
			must(t, err)
		}
		if state != "ready" {
			t.Fatal("expected a mining challenge", state)
		}
		_, err = s.run(accounts, "visit", at, voter, at)
		must(t, err)
		next, err := redis.Int64(s.do("HGET", s.prefix+"u:"+voter, "next"))
		must(t, err)
		if next-at != 600 {
			t.Errorf("%s vote: next mining wait %d, want 600", voter, next-at)
		}
	}
	const idle = 600 << 7
	vote("up", "undone")
	vote("undo", "undone")
	balance(t, s, "undone", 10)
	checkWait("undone", now+1, idle)
	balance(t, s, "undone", 12)
	vote("down", "pending")
	checkWait("pending", now+59, idle)
	// Temporarily spending 3 of 10 must not qualify for the 5-point reward.
	balance(t, s, "pending", 9)
	vote("down", "paid")
	_, err = s.run(votes, "settle", now+60)
	must(t, err)
	checkWait("paid", now+61, 0)
	balance(t, s, "paid", 12) // 7 + 5 after settlement

	// A vote refunded because the story disappeared also costs nothing.
	vote("up", "refunded")
	_, err = s.run(moderate, "remove", now+61, "writer", post.ID, "")
	must(t, err)
	_, err = s.run(votes, "settle", now+62)
	must(t, err)
	balance(t, s, "refunded", 10)
	checkWait("refunded", now+63, idle)
	balance(t, s, "refunded", 12)
	for _, voter := range []string{"undone", "pending", "paid", "refunded"} {
		exists, err := redis.Bool(s.do("EXISTS", s.prefix+"voting:"+voter))
		must(t, err)
		if exists {
			t.Errorf("%s still has a pending vote balance", voter)
		}
	}
}

func TestRedisRequestBudget(t *testing.T) {
	s := testStore(t)
	a, err := newApp(s, "https://example.test")
	must(t, err)
	// Hold one connection per admitted request, plus a maintenance job.
	for i := 0; i <= cap(a.slots); i++ {
		c := s.primary.Get()
		defer c.Close()
		if err := c.Err(); err != nil {
			t.Fatalf("connection %d: %v", i+1, err)
		}
	}
}
