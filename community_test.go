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
	if page := view(path, 200); !strings.Contains(page, "doesn’t exist yet") || !strings.Contains(page, "Log in to propose #fitness") {
		t.Fatal("missing invitation")
	}
	f := url.Values{"sub": {"fitness"}, "nonce": {q.issue("propose", q.CSRF, now)}}
	must(t, q.post("/propose", f))
	if q.w.Header().Get("Location") != path || !strings.Contains(view(path, 200), "Log in to back #fitness") {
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
	if body := view(path, 200); !strings.Contains(body, "Community info") || !strings.Contains(body, "/u/bob") {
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
	for _, key := range []string{"subs", "proposals", "proposal-versions", "quorum", "founders:fitness"} {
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
	for i := 1; i <= 9; i++ {
		body := getPage(t, q.app, "/s/music", 200, nil).Body.String()
		if !strings.Contains(body, num(int64(i))+"/10 votes") {
			t.Fatalf("wrong count with %d founders", i)
		}
		name := "member" + num(int64(i))
		founder(t, s, name)
		state, err := s.run(communities, "back", now, name, "music", q.Required)
		must(t, err)
		if (state == "open") != (i == 9) {
			t.Fatalf("unexpected state %s after %d backers", state, i)
		}
	}
	checkFunds(t, s, "alice", 4088, 0)
	checkFunds(t, s, "member9", 4088, 0)
	body := getPage(t, q.app, "/communities", 200, nil).Body.String()
	intro, _, _ := strings.Cut(body, "</p>")
	if !strings.Contains(intro, "keep the discussion going") || strings.Count(intro, "<strong>") != 1 {
		t.Fatal("expected one introductory paragraph with selective emphasis")
	}
	for _, want := range []string{"Each community is completely separate", "never appear on Home.</strong>", "30 days", "10 votes within 7 days", "/s/music"} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q", want)
		}
	}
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
	_, err = s.run(communities, "subscribe", opened, "alice", "music")
	must(t, err)
	q := authorRequest(t, s, "alice", now)
	listed := func(at int64) bool {
		t.Helper()
		w := httptest.NewRecorder()
		q.Now, q.w, q.r = at, w, httptest.NewRequest("GET", "/communities", nil)
		must(t, q.read("/communities"))
		return strings.Contains(w.Body.String(), `href="/s/music"`)
	}
	if !listed(opened+1) || listed(opened+directoryLifetime) {
		t.Fatal("wrong initial listing window")
	}
	getPage(t, q.app, "/s/music", 200, nil)
	story := &item{Sub: "music", content: content{Title: "New music"}}
	_, err = s.insert(story, "bob", "", "", now)
	must(t, err)
	if !listed(now) {
		t.Fatal("new story did not relist community")
	}
	// Simulate an existing installation with a story but no activity index.
	_, err = s.do("DEL", s.prefix+"directory")
	must(t, err)
	must(t, s.upgrade(communityUpgrade, defaultBackers))
	_, err = s.insert(&item{Root: story.ID, Parent: story.ID, content: content{Text: "A reply"}}, "alice", "", "", now+86400)
	must(t, err)
	if !listed(now+directoryLifetime-1) || listed(now+directoryLifetime) {
		t.Fatal("only a story should refresh the directory")
	}
	subscribed, err := redis.Bool(s.do("SISMEMBER", s.prefix+"following:alice", "music"))
	must(t, err)
	rows, err := (&page{request: q}).communityRows("music")
	must(t, err)
	if !subscribed || len(rows) != 1 || rows[0].Opened != opened {
		t.Fatal("unlisting changed the subscription or opening date")
	}
}
