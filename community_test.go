package main

import (
	"fmt"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func checkFunds(t *testing.T, s *store, name string, available, held int64) {
	t.Helper()
	u, err := s.lookup(name)
	must(t, err)
	if u.Balance != available || u.Held != held {
		t.Fatalf("%s has %d available, %d held, want %d and %d", name, u.Balance, u.Held, available, held)
	}
}

func TestNumericNames(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	for _, name := range []string{"3d_artist", "007"} {
		key := founder(t, s, name)
		q := authorRequest(t, s, name, now)
		must(t, q.login(name, key))
		getPage(t, q.app, "/u/"+name, 200, nil)
	}
	if username.MatchString("_abc") || validCommunity("1") || validCommunity("3-d") || !validCommunity("3d") {
		t.Fatal("invalid character or length rules")
	}
	q := authorRequest(t, s, "007", now)
	q.Required, q.CSRF = 1, token()
	must(t, q.post("/propose", url.Values{"sub": {"6502"}, "nonce": {q.issue("propose", q.CSRF, now)}}))
	p := &page{request: q}
	rows, err := p.communityRows("6502")
	must(t, err)
	backer := authorRequest(t, s, "3d_artist", now)
	must(t, backer.post("/back", url.Values{"sub": {"6502"}, "version": {num(rows[0].Version)}}))
	body := getPage(t, q.app, "/s/6502", 200, nil).Body.String()
	if !strings.Contains(body, "/u/007") || !strings.Contains(body, "/u/3d_artist") {
		t.Fatal("lost numeric founders")
	}
	must(t, p.loadTransactions(ledgerLimit))
	if len(p.Transactions) < 2 || p.Transactions[0].Link != "/s/6502" || p.Transactions[1].Link != "/s/6502" {
		t.Fatal("numeric community must not be resolved as a story")
	}
}

func TestProposalOrder(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	for _, name := range []string{"alice", "bob", "carol"} {
		founder(t, s, name)
	}
	a, err := newApp(s, "https://example.test")
	must(t, err)
	for i, sub := range []string{"music", "art", "books"} {
		_, err := s.run(communities, "propose", now-3+int64(i), "alice", sub, defaultBackers)
		must(t, err)
	}
	check := func(names ...string) {
		t.Helper()
		html := getPage(t, a, "/communities", 200, nil).Body.String()
		for _, name := range names {
			_, rest, found := strings.Cut(html, `href="/s/`+name+`"`)
			if !found {
				t.Fatalf("expected proposal order %v", names)
			}
			html = rest
		}
	}
	for _, sub := range []string{"art", "music"} {
		_, err := s.run(communities, "back", now, "bob", sub)
		must(t, err)
	}
	_, err = s.run(communities, "back", now, "carol", "music")
	must(t, err)
	check("music", "art", "books")
	_, err = s.do("DEL", s.prefix+"proposal-votes")
	must(t, err)
	_, err = s.run(communities, "adopt", now)
	must(t, err)
	check("music", "art", "books")
	_, err = s.run(communities, "withdraw", now, "carol", "music")
	must(t, err)
	check("art", "music", "books") // Equal votes, newer proposal first.
}

func TestCommunityInvitation(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	for _, name := range []string{"alice", "bob", "carlo"} {
		founder(t, s, name)
	}
	q := authorRequest(t, s, "alice", now)
	q.Required = 2 // Custom target for this proposal.
	q.CSRF = token()
	view := func(path string, status int) string {
		t.Helper()
		w := httptest.NewRecorder()
		q.ServeHTTP(w, httptest.NewRequest("GET", q.origin+path, nil))
		if w.Code != status {
			t.Fatalf("%s returned %d, want %d", path, w.Code, status)
		}
		return w.Body.String()
	}
	for _, path := range []string{"/s/www", "/s/admin", "/s/ab/cd", "/s/!!"} {
		view(path, 404)
	}
	const path = "/s/fitness"
	if page := view(path, 200); !strings.Contains(page, "doesn’t exist yet") || !strings.Contains(page, "Log in to propose /fitness") {
		t.Fatal("missing invitation")
	}
	f := url.Values{"sub": {"fitness"}, "nonce": {q.issue("propose", q.CSRF, now)}}
	must(t, q.post("/propose", f))
	if q.w.Header().Get("Location") != path || !strings.Contains(view(path, 200), "Log in to back /fitness") {
		t.Fatal("proposal URL or guest action incorrect")
	}
	q.Required = 9 // Existing proposals retain their original target.
	p := &page{request: q}
	rows, err := p.communityRows("fitness")
	must(t, err)
	pr := rows[0]
	if !pr.IsCreator() || !pr.Backed || pr.Count != 0 || pr.Required != 2 || pr.Expires() != now+7*86400 || pr.Remaining() != "7d left" {
		t.Fatal("invalid proposal state")
	}
	b := authorRequest(t, s, "bob", now)
	vote := url.Values{"sub": {"fitness"}, "version": {num(pr.Version)}}
	refused(t, b.post("/withdraw", vote))
	must(t, b.post("/back", vote))
	refused(t, b.post("/back", vote))
	checkFunds(t, s, "bob", 4088, 8)
	if !strings.Contains(view("/communities", 200), "2/3 votes") {
		t.Fatal("directory missing vote")
	}
	art := "z" + strings.Repeat("25ae", 64)
	_, err = s.do("HSET", s.prefix+"u:bob", "avatar", art)
	must(t, err)
	if body := view(path, 200); !strings.Contains(body, "2 of 3 votes") || !strings.Contains(body, string(avatar("bob", art))) {
		t.Fatal("proposal missing custom vote target or backer avatar")
	}
	must(t, b.post("/withdraw", vote))
	checkFunds(t, s, "bob", 4096, 0)
	refused(t, b.post("/back", vote)) // stale resubmission
	rows, err = p.communityRows("fitness")
	must(t, err)
	vote.Set("version", num(rows[0].Version))
	must(t, b.post("/back", vote))
	must(t, q.post("/withdraw", vote))
	checkFunds(t, s, "alice", 4096, 0)
	checkFunds(t, s, "bob", 4096, 0)
	refused(t, q.post("/propose", f)) // reloading cannot recreate a cancelled proposal
	f.Set("nonce", q.issue("propose", q.CSRF, now))
	q.Required = 1
	must(t, q.post("/propose", f))
	refused(t, b.post("/back", vote)) // same name and timestamp, different proposal
	// A sweep past the old deadline must leave the vote open and funded.
	q.Now = now + 2*86400 + 3600
	_, err = s.run(communities, "expire", q.Now)
	must(t, err)
	rows, err = p.communityRows("fitness")
	must(t, err)
	if len(rows) != 1 || rows[0].Remaining() != "4d 23h left" {
		t.Fatal("proposal did not survive the old deadline")
	}
	checkFunds(t, s, "alice", 4088, 8)
	vote.Set("version", num(rows[0].Version))
	b.Now = now + proposalLifetime - 1
	must(t, b.post("/back", vote))
	refused(t, q.post("/withdraw", vote))
	_, err = s.run(communities, "expire", now+proposalLifetime)
	must(t, err)
	for _, name := range []string{"alice", "bob"} {
		checkFunds(t, s, name, 4088, 0)
	}
	if body := view(path, 200); !strings.Contains(body, "[info]") || !strings.Contains(body, "/u/bob") {
		t.Fatal("opened community did not retain founders")
	}
}

func TestLegacyProposalRefund(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	// These two members paid under the previous rules. One has already
	// spent the rest of the balance and the other is over the normal cap.
	for _, name := range []string{"alice", "bob"} {
		founder(t, s, name)
	}
	_, err := s.do("HSET", s.prefix+"u:alice", "balance", 0)
	must(t, err)
	_, err = s.do("RPUSH", s.prefix+"founders:fitness", "alice", "bob")
	must(t, err)
	_, err = s.do("EXPIRE", s.prefix+"founders:fitness", 30*86400)
	must(t, err)
	_, err = s.do("ZADD", s.prefix+"proposals", now-proposalLifetime+1, "fitness")
	must(t, err)
	_, err = s.do("HSET", s.prefix+"quorum", "fitness", 2)
	must(t, err)
	for i := 0; i < 2; i++ {
		_, err = s.run(communities, "adopt", now)
		must(t, err)
	}
	ttl, err := redis.Int(s.do("TTL", s.prefix+"founders:fitness"))
	must(t, err)
	if ttl != -1 {
		t.Fatal("founder records can expire before their refunds")
	}
	_, err = s.run(communities, "expire", now)
	must(t, err)
	checkFunds(t, s, "alice", 0, 8)
	checkFunds(t, s, "bob", 4096, 8)
	// Multiple workers and a last-second backer may race. At the exact
	// deadline no vote can open the community and all holds are returned.
	founder(t, s, "carlo")
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.run(communities, "expire", now+1); err != nil {
				t.Error(err)
			}
		}()
	}
	_, err = s.run(communities, "back", now+1, "carlo", "fitness", 2)
	refused(t, err)
	wg.Wait()
	checkFunds(t, s, "alice", 8, 0)
	checkFunds(t, s, "bob", 4104, 0)
	checkFunds(t, s, "carlo", 4096, 0)
	for _, key := range []string{"subs", "proposals", "proposal-votes", "proposal-versions", "quorum", "founders:fitness"} {
		exists, err := redis.Bool(s.do("EXISTS", s.prefix+key))
		must(t, err)
		if exists {
			t.Fatal("unsettled proposal", key)
		}
	}
}

func TestHeldStreetcredLimits(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	_, err := s.run(accounts, "register", now, "alice", digest(token()), token(), "network", "network", 192)
	must(t, err)
	founder(t, s, "bob")
	key := s.prefix + "u:alice"
	_, err = s.do("HSET", key, "balance", 100, "reading", 600)
	must(t, err)
	_, err = s.run(communities, "propose", now, "alice", "fitness", 2)
	must(t, err)
	checkFunds(t, s, "alice", 92, 8)
	state, err := s.run(accounts, "reading", now+601, "alice")
	must(t, err)
	if state != "full" {
		t.Fatal("holding streetcred bypassed mining limit")
	}
	_, err = s.do("HSET", key, "balance", 247)
	must(t, err)
	_, err = s.run(accounts, "send", now, "bob", "alice", 2, token())
	refused(t, err)
	_, err = s.run(communities, "expire", now+proposalLifetime)
	must(t, err)
	checkFunds(t, s, "alice", 255, 0)
}

func TestTenFoundingVotes(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "alice")
	q := authorRequest(t, s, "alice", now)
	q.CSRF = token()
	must(t, q.post("/propose", url.Values{"sub": {"music"}, "nonce": {q.issue("propose", q.CSRF, now)}}))
	founders := []string{"alice"}
	for i := 1; i <= 9; i++ {
		body := getPage(t, q.app, "/s/music", 200, nil).Body.String()
		needed := fmt.Sprintf("%d more votes to open /music", 10-i)
		if i == 9 {
			needed = "1 more vote to open /music"
		}
		if !strings.Contains(body, num(int64(i))+" of 10 votes") || !strings.Contains(body, needed) ||
			strings.Count(body, "</span>empty</div>") != 10-i {
			t.Fatalf("wrong proposal progress with %d founders", i)
		}
		name := "member" + num(int64(i))
		founder(t, s, name)
		founders = append(founders, name)
		state, err := s.run(communities, "back", now, name, "music", q.Required)
		must(t, err)
		if (state == "open") != (i == 9) {
			t.Fatalf("unexpected state %s after %d backers", state, i)
		}
	}
	checkFunds(t, s, "alice", 4088, 0)
	checkFunds(t, s, "member9", 4088, 0)
	for _, name := range founders {
		follows, err := redis.Bool(s.do("SISMEMBER", s.prefix+"following:"+name, "music"))
		must(t, err)
		if !follows {
			t.Fatalf("founder %s was not subscribed at opening", name)
		}
	}
	body := getPage(t, q.app, "/communities", 200, nil).Body.String()
	intro, _, _ := strings.Cut(body, "</p>")
	if !strings.Contains(intro, "keep the discussion going") || strings.Count(intro, "<strong>") != 1 {
		t.Fatal("expected one introductory paragraph with selective emphasis")
	}
	for _, want := range []string{"Each community is completely separate", "never enter the Home ranking.</strong>", "past 7 days", "10 votes within 7 days"} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q", want)
		}
	}
	if strings.Contains(body, "/s/music") {
		t.Fatal("empty community listed before its first story")
	}
	getPage(t, q.app, "/s/music", 200, nil)
}

func TestFoundingSubscriptions(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	for _, name := range []string{"alice", "bob", "carlo", "dana"} {
		founder(t, s, name)
	}
	act := func(op, name, sub string) {
		t.Helper()
		_, err := s.run(communities, op, now, name, sub, 2)
		must(t, err)
	}
	check := func(name string, want ...string) {
		t.Helper()
		got, err := redis.Strings(s.do("SMEMBERS", s.prefix+"following:"+name))
		must(t, err)
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Fatalf("%s follows %v, want %v", name, got, want)
		}
	}
	act("propose", "alice", "retro")
	act("back", "bob", "retro")
	act("withdraw", "alice", "retro")
	act("propose", "alice", "games")
	act("back", "bob", "games")
	now += proposalLifetime
	_, err := s.run(communities, "expire", now)
	must(t, err)

	act("propose", "alice", "music")
	act("back", "bob", "music")
	check("alice")
	check("bob")
	act("withdraw", "bob", "music")
	act("back", "carlo", "music")
	// A backer can fill their last slot while the proposal is pending.
	var full []string
	for i := range 32 {
		sub := fmt.Sprintf("sub%02d", i)
		full = append(full, sub)
		_, err := s.do("SADD", s.prefix+"following:carlo", sub)
		must(t, err)
	}
	act("back", "dana", "music")
	check("alice", "music")
	check("bob")
	check("carlo", full...)
	check("dana", "music")
	_, err = s.run(communities, "subscribe", now, "carlo", "music")
	refused(t, err)
	act("unsubscribe", "alice", "music")
	_, err = s.run(communities, "adopt", now)
	must(t, err)
	check("alice")
}

func TestDirectoryUpgrade(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	for _, name := range []string{"alice", "bob", "carlo"} {
		founder(t, s, name)
	}
	p := &page{request: authorRequest(t, s, "alice", now)}
	for _, op := range []string{"propose", "back"} {
		name := "alice"
		if op == "back" {
			name = "bob"
		}
		_, err := s.run(communities, op, now-300, name, "music", 2)
		must(t, err)
	}
	before, err := p.communityRows("music")
	must(t, err)
	must(t, s.upgrade(communityUpgrade, defaultBackers))
	must(t, s.upgrade(communityUpgrade, defaultBackers))
	rows, err := p.communityRows("music")
	must(t, err)
	if len(rows) != 1 || rows[0].Required != 9 || rows[0].Count != 1 || rows[0].Expires() != before[0].Expires() {
		t.Fatal("upgrade changed existing votes or deadline")
	}
	_, err = s.run(communities, "back", now, "carlo", "music", 9, before[0].Version)
	refused(t, err)
	checkFunds(t, s, "carlo", 4096, 0)
	checkFunds(t, s, "bob", 4088, 8)
	_, err = s.run(communities, "expire", rows[0].Expires())
	must(t, err)
	checkFunds(t, s, "alice", 4096, 0)
	checkFunds(t, s, "bob", 4096, 0)
}

func TestDirectoryOrder(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	q := authorRequest(t, s, "operator", now)
	check := func(want ...communityEntry) {
		t.Helper()
		p := &page{request: q}
		must(t, p.loadDirectory())
		if !slices.Equal(p.Directory, want) {
			t.Fatalf("directory = %v, want %v", p.Directory, want)
		}
	}
	check()
	post := func(sub string) int64 {
		t.Helper()
		story := &item{Sub: sub, content: content{Title: "Story"}}
		_, err := s.insert(story, "operator", "", "", now)
		must(t, err)
		return story.ID
	}
	post("") // Home and /home are distinct.
	post("home")
	first, second := post("music"), post("music")
	_, err := s.insert(&item{Root: first, Parent: first, content: content{Text: "Reply"}}, "operator", "", "", now)
	must(t, err)
	check(communityEntry{"music", 2}, communityEntry{"home", 1})
	_, err = s.do("DEL", s.prefix+"directory:posts")
	must(t, err)
	must(t, s.upgrade(directoryUpgrade, now-directoryLifetime))
	check(communityEntry{"music", 2}, communityEntry{"home", 1})
	_, err = s.run(moderate, "merge", now, "operator", second, "", first)
	must(t, err)
	check(communityEntry{"home", 1}, communityEntry{"music", 1})
	must(t, s.finishModeration())
	_, err = s.run(moderate, "remove", now, "operator", first, "")
	must(t, err)
	check(communityEntry{"home", 1})
	q.Now += directoryLifetime
	check() // Even before the worker runs.
	_, err = s.run(communities, "expire", q.Now)
	must(t, err)
	check()
	now = q.Now
	post("home")
	check(communityEntry{"home", 2})
}

func TestDirectoryBounds(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	// The name index must also reach sites with all prior upgrades.
	for _, key := range []string{"directory:upgrade", "directory:posts:upgrade", "directory:weekly:upgrade"} {
		_, err := s.do("SET", s.prefix+key, "done")
		must(t, err)
	}
	args := []any{s.prefix + "subs", now, "stale", now, "empty", now, "summer"}
	_, err := s.do("ZADD", s.prefix+"directory", now, "stale", now, "empty")
	must(t, err)
	_, err = s.do("ZADD", s.prefix+"directory:posts", -99, "stale", 0, "empty")
	must(t, err)
	_, err = s.do("ZADD", s.prefix+"new:stale", 1, 1)
	must(t, err)
	_, err = s.do("HSET", s.prefix+"i:1", "time", now-7*86400)
	must(t, err)
	for i := 0; i < 510; i++ {
		sub := fmt.Sprintf("sub%03d", i)
		args = append(args, now, sub)
		_, err = s.do("ZADD", s.prefix+"new:"+sub, i+2, i+2)
		must(t, err)
		_, err = s.do("HSET", s.prefix+"i:"+num(int64(i+2)), "time", now)
		must(t, err)
	}
	_, err = s.do("ZADD", args...)
	must(t, err)
	_, err = s.do("ZADD", s.prefix+"new:sub509", 0, 0)
	must(t, err)
	cursor, err := s.run(directoryUpgrade, now-directoryLifetime)
	must(t, err)
	if cursor == "done" {
		t.Fatal("directory rebuild must be batched")
	}
	must(t, s.upgrade(directoryUpgrade, now-directoryLifetime))
	count, err := redis.Int(s.do("ZCARD", s.prefix+"directory:posts"))
	must(t, err)
	founder(t, s, "alice")
	p := &page{request: authorRequest(t, s, "alice", now)}
	must(t, p.loadDirectory())
	if count != 510 || len(p.Directory) != 500 || p.Directory[0].Name != "sub509" || p.Directory[499].Name != "sub498" {
		t.Fatal("expected the 500 highest ranked active communities across all upgrade batches")
	}
	search := func(query string) string {
		return getPage(t, p.app, "/communities?q="+query, 200, nil).Body.String()
	}
	if body := search("emp"); !strings.Contains(body, "/s/empty") || !strings.Contains(body, "0 posts") {
		t.Fatal("upgrade missed an empty community")
	}
	if body := search("stale"); !strings.Contains(body, "/s/stale") || !strings.Contains(body, "1 post<") {
		t.Fatal("inactive community lost its post count")
	}
	if body := search("sub"); !strings.Contains(body, "/s/sub024") || strings.Contains(body, "/s/sub025") ||
		!strings.Contains(body, "/communities?page=2&amp;q=sub") {
		t.Fatal("expected the first 25 alphabetical matches and a next page")
	}
	if body := search("sub&page=21"); !strings.Contains(body, "/s/sub500") || !strings.Contains(body, "/s/sub509") ||
		strings.Contains(body, "/s/sub499") || strings.Contains(body, "/s/summer") || strings.Contains(body, "More →") {
		t.Fatal("search should include matches beyond the popular directory limit")
	}
	if body := search("sub&page=22"); !strings.Contains(body, "No open communities found") {
		t.Fatal("search continued past the last matching name")
	}
}

func TestCommunitySearch(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "alice")
	founder(t, s, "bob")
	a, err := newApp(s, "https://example.test")
	must(t, err)
	for _, sub := range []string{"music", "musicians", "movies"} {
		_, err = s.run(communities, "propose", now, "alice", sub, 1)
		must(t, err)
	}
	for _, sub := range []string{"music", "movies"} {
		_, err = s.run(communities, "back", now, "bob", sub, 1)
		must(t, err)
	}
	for _, query := range []string{"mus", " /MuS ", "/s/music"} {
		body := getPage(t, a, "/communities?q="+url.QueryEscape(query), 200, nil).Body.String()
		if !strings.Contains(body, `href="/s/music"`) || strings.Contains(body, "/s/movies") || strings.Contains(body, "/s/musicians") {
			t.Fatalf("expected only matching open communities for %q", query)
		}
	}
	for _, query := range []string{"musicians", "/", "*", "xyz"} {
		body := getPage(t, a, "/communities?q="+url.QueryEscape(query), 200, nil).Body.String()
		if !strings.Contains(body, "No open communities found") {
			t.Fatalf("unexpected match for %q", query)
		}
	}
}

func TestDirectoryActivity(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	opened := now - directoryLifetime - 86400
	founder(t, s, "alice")
	founder(t, s, "bob")
	_, err := s.run(communities, "propose", opened, "alice", "music", 1)
	must(t, err)
	_, err = s.run(communities, "back", opened, "bob", "music", 1)
	must(t, err)
	q := authorRequest(t, s, "alice", now)
	listed := func(at int64) bool {
		t.Helper()
		w := httptest.NewRecorder()
		q.Now, q.w, q.r = at, w, httptest.NewRequest("GET", "/communities", nil)
		must(t, q.read("/communities"))
		header, body, ok := strings.Cut(w.Body.String(), "</header>")
		if !ok || !strings.Contains(header, `href="/s/music"`) {
			t.Fatal("an unlisted community must stay in the subscriber's menu")
		}
		return strings.Contains(body, `href="/s/music"`)
	}
	if listed(opened + 1) {
		t.Fatal("opening a community is not a story")
	}
	getPage(t, q.app, "/s/music", 200, nil)
	story := &item{Sub: "music", content: content{Title: "New music"}}
	_, err = s.insert(story, "bob", "", "", now)
	must(t, err)
	if !listed(now) {
		t.Fatal("new story did not relist community")
	}
	body := q.w.(*httptest.ResponseRecorder).Body.String()
	if !strings.Contains(body, "<h2>Popular communities</h2>") || !strings.Contains(body, "<span>/music</span>") ||
		strings.Contains(body, `href="#proposals"`) {
		t.Fatal("wrong directory heading, label or proposal shortcut")
	}
	// Simulate an existing installation with a story but no activity index.
	_, err = s.do("DEL", s.prefix+"directory")
	must(t, err)
	must(t, s.upgrade(directoryUpgrade, now-directoryLifetime))
	_, err = s.insert(&item{Root: story.ID, Parent: story.ID, content: content{Text: "A reply"}}, "alice", "", "", now+86400)
	must(t, err)
	if !listed(now+7*86400-1) || listed(now+7*86400) {
		t.Fatal("only a story should refresh the directory")
	}
	// Removing the sole recent story must fall back to the older story's date.
	recent := &item{Sub: "music", content: content{Title: "Encore"}}
	_, err = s.insert(recent, "bob", "", "", q.Now)
	must(t, err)
	if !listed(q.Now) {
		t.Fatal("new story failed to relist community")
	}
	_, err = s.run(moderate, "delete", q.Now, "bob", recent.ID, "encore", 0)
	must(t, err)
	if listed(q.Now) {
		t.Fatal("a deleted story kept the community listed")
	}
	subscribed, err := redis.Bool(s.do("SISMEMBER", s.prefix+"following:alice", "music"))
	must(t, err)
	rows, err := (&page{request: q}).communityRows("music")
	must(t, err)
	if !subscribed || len(rows) != 1 || rows[0].Opened != opened {
		t.Fatal("unlisting changed the subscription or opening date")
	}
}
