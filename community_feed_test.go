package main

import (
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/gomodule/redigo/redis"
)

func TestCommunityNavigation(t *testing.T) {
	s, now, key := moderatorFixture(t)
	story := &item{Sub: "music", content: content{Title: "Jazz"}}
	_, err := s.insert(story, "alice", "", "", now)
	must(t, err)
	q := authorRequest(t, s, "david", now)
	must(t, q.login("david", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	header := func(path string) string {
		t.Helper()
		head, _, ok := strings.Cut(getPage(t, q.app, path, 200, session).Body.String(), "</header>")
		if !ok {
			t.Fatalf("missing header on %s", path)
		}
		return head
	}
	const menu = `class="community-menu"`
	const directory = `href="/communities"`
	plain := func() {
		t.Helper()
		head := header("/")
		if strings.Contains(head, menu) || !strings.Contains(head, directory) {
			t.Fatal("members without subscriptions need a direct link to the directory")
		}
	}
	plain()
	change := func(op, sub string) {
		t.Helper()
		_, err := s.run(communities, op, now, "david", sub)
		must(t, err)
	}
	change("subscribe", "music")
	if !strings.Contains(header("/"), menu) {
		t.Fatal("missing menu after first subscription")
	}
	change("subscribe", "home")
	for _, suffix := range []string{"", "?show=new", "?show=new&since=1"} {
		path := story.Permalink() + suffix
		member := getPage(t, q.app, path, 200, session).Body.String()
		guest := getPage(t, q.app, path, 200, nil).Body.String()
		for _, html := range []string{member, guest} {
			head, _, _ := strings.Cut(html, "</header>")
			if strings.Count(head, `class="community-banner"`) != 1 ||
				!strings.Contains(head, `<div class="community-name">`) ||
				!strings.Contains(head, `<a href="/s/music"><span>`) ||
				!strings.Contains(head, `href="/admins?sub=music"`) ||
				!strings.Contains(html, `>Jazz</a>`) ||
				!strings.Contains(head, `href="/modlog?sub=music"`) ||
				!strings.Contains(head, `<title>Jazz · Macchina Zero</title>`) ||
				strings.Contains(html, `class="tag" href="/s/music"`) {
				t.Errorf("%s: discussion lost its community banner or story title", path)
			}
		}
		if !strings.Contains(member, `value="unsubscribe" aria-label="Unsubscribe from /music">Unsubscribe`) ||
			!strings.Contains(member, `title="Receive new top-level comments`) {
			t.Errorf("%s: community and story subscriptions must be independent", path)
		}
	}
	for _, path := range []string{"/s/music", "/s/music?show=new"} {
		html := getPage(t, q.app, path, 200, session).Body.String()
		if !strings.Contains(html, `class="community-banner"`) || !strings.Contains(html, `>Jazz</a>`) ||
			strings.Contains(html, `class="tag" href="/s/music"`) {
			t.Errorf("%s: expected the community in the banner only, without a repeated story tag", path)
		}
	}
	if body := getPage(t, q.app, "/following", 200, session).Body.String(); !strings.Contains(body, `class="tag" href="/s/music"`) {
		t.Fatal("stories in mixed feeds still need their community tag")
	}
	home := &item{content: content{Title: "On Home"}}
	_, err = s.insert(home, "bruno", "", "", now)
	must(t, err)
	if strings.Contains(header(home.Permalink()), `class="community-banner"`) {
		t.Fatal("Home stories should not have a community banner")
	}
	for _, path := range []string{"/", story.Permalink()} {
		member, _, _ := strings.Cut(header(path), "</head>")
		guest, _, _ := strings.Cut(getPage(t, q.app, path, 200, nil).Body.String(), "</head>")
		if member != guest {
			t.Fatalf("subscriptions changed public metadata on %s", path)
		}
	}
	for _, path := range []string{"/", "/new", "/comments", "/following", "/s/music", "/s/music?show=new", story.Permalink(), "/submit?sub=music", "/account", "/communities"} {
		head := header(path)
		_, links, ok := strings.Cut(head, menu)
		links, _, _ = strings.Cut(links, "</details>")
		if !ok || !strings.Contains(links, directory) || !strings.Contains(links, `href="/following"`) ||
			!strings.Contains(links, `href="/"`) || !strings.Contains(links, `href="/s/home"`) ||
			strings.Index(links, `href="/s/music"`) <= strings.Index(links, `href="/s/home"`) {
			t.Fatalf("wrong menu or order on %s", path)
		}
		if path == "/following" && (strings.Contains(head, `aria-current="page">Top`) || !strings.Contains(links, `href="/following" aria-current="page"`)) {
			t.Fatal("Following and Top have different ordering")
		}
		if path == story.Permalink() && (!strings.Contains(links, `href="/s/music" aria-current="true"`) || !strings.Contains(head, `href="/submit?sub=music"`)) {
			t.Fatal("thread lost its community")
		}
	}
	if strings.Contains(getPage(t, q.app, "/", 200, nil).Body.String(), menu) {
		t.Fatal("subscriptions exposed to a guest")
	}
	change("unsubscribe", "home")
	change("unsubscribe", "music")
	plain()
}

func TestCommunityHeaderActionsOnStory(t *testing.T) {
	s, now, key := moderatorFixture(t)
	story := &item{Sub: "music", content: content{Title: "Jazz"}}
	_, err := s.insert(story, "bruno", "", "", now)
	must(t, err)
	q := authorRequest(t, s, "alice", now)
	must(t, q.login("alice", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	next := story.Link() + "?show=new"
	html := getPage(t, q.app, story.Permalink()+"?show=new", 200, session).Body.String()
	header, rest, _ := strings.Cut(html, "</header>")
	if strings.Count(header, `name="next" value="`+next+`"`) != 2 || !strings.Contains(header, `action="/subscribe"`) ||
		!strings.Contains(header, `action="/community/description"`) || !strings.Contains(rest, `action="/story/subscribe"`) {
		t.Fatal("expected community actions to return to the discussion and a separate post subscription")
	}
	for path, form := range map[string]url.Values{
		"/subscribe":             {"sub": {"music"}, "action": {"unsubscribe"}, "next": {next}},
		"/community/description": {"sub": {"music"}, "previous": {""}, "description": {"Jazz and blues"}, "next": {next}},
	} {
		q.w = httptest.NewRecorder()
		must(t, q.post(path, form))
		if q.w.Header().Get("Location") != next {
			t.Errorf("%s lost the current discussion or tab", path)
		}
	}
}

func TestCommunityDescription(t *testing.T) {
	s, now, key := moderatorFixture(t)
	_, err := s.do("HSET", s.prefix+"u:david", "mod:music", 1)
	must(t, err)
	q := authorRequest(t, s, "david", now)
	must(t, q.login("david", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	const path = "/community/description"
	const text = "Jazz & <blues>"
	form := url.Values{"sub": {"music"}, "show": {"comments"}, "description": {"  " + text + "  "}, "previous": {""}}
	refused(t, authorRequest(t, s, "elena", now).post(path, form)) // Ordinary members cannot change the description.
	must(t, q.post(path, form))
	if q.w.Header().Get("Location") != "/s/music?show=comments" {
		t.Fatal("save lost the selected tab")
	}
	must(t, q.post(path, form)) // An identical retry is harmless.
	log := getPage(t, q.app, "/modlog?sub=music", 200, nil).Body.String()
	if strings.Count(log, "updated the community description") != 1 || !strings.Contains(log, "/u/david") || strings.Contains(log, "Jazz") {
		t.Fatal("expected a single logged change without the description")
	}
	for _, tab := range []string{"", "?show=new", "?show=comments"} {
		body := getPage(t, q.app, "/s/music"+tab, 200, nil).Body.String()
		if !strings.Contains(body, "Jazz &amp; &lt;blues&gt;") || !strings.Contains(body, "[info]") ||
			strings.Contains(body, path) || strings.Index(body, "Jazz") > strings.Index(body, `class="tabs"`) {
			t.Fatal("guest banner missing, misplaced or editable")
		}
	}
	if !strings.Contains(getPage(t, q.app, "/s/music", 200, session).Body.String(), path) {
		t.Fatal("moderator cannot edit the description")
	}
	form.Set("description", "A different description")
	refused(t, q.post(path, form)) // Stale form.
	form.Set("sub", "home")
	refused(t, q.post(path, form))
	form.Set("sub", "music")
	form.Set("previous", text)
	for _, invalid := range []string{"two\nlines", "rtl\u202e", strings.Repeat("à", 81)} {
		form.Set("description", invalid)
		refused(t, q.post(path, form))
	}
	form.Del("description")
	refused(t, q.post(path, form))
	form.Set("description", "")
	must(t, q.post(path, form))
	if !strings.Contains(getPage(t, q.app, "/s/music", 200, nil).Body.String(), "[info]") {
		t.Fatal("clearing the description lost the disclosure")
	}
	// A demotion between the request's account lookup and the write wins.
	_, err = s.do("HDEL", s.prefix+"u:david", "mod:music")
	must(t, err)
	form.Set("previous", "")
	form.Set("description", "Too late")
	refused(t, q.post(path, form))
}

func TestPostingCommunity(t *testing.T) {
	s, now, key := moderatorFixture(t)
	q := authorRequest(t, s, "elena", now)
	must(t, q.login("elena", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	for suffix, destination := range map[string]string{"": "Home", "?sub=home": "/home", "?sub=music": "/music"} {
		body := getPage(t, q.app, "/submit"+suffix, 200, session).Body.String()
		if strings.Contains(body, `name="sub"`) || !strings.Contains(body, "Submit to "+destination+"</h1>") ||
			!strings.Contains(body, `action="/submit`+suffix+`"`) || !strings.Contains(body, `name="byline" value="anonymous"`) ||
			strings.Contains(body, "/pass") {
			t.Fatalf("incorrect posting form for %s", destination)
		}
		guest := getPage(t, q.app, "/submit"+suffix, 200, nil).Body.String()
		if !strings.Contains(guest, `name="next" value="/submit`+suffix+`"`) || strings.Contains(guest, `name="byline"`) {
			t.Fatal("expected login with the community destination")
		}
		anon := getPage(t, q.app, "/anonymous"+suffix, 200, session).Body.String()
		if strings.Contains(anon, `name="sub"`) || !strings.Contains(anon, `action="/anonymous`+suffix+`"`) {
			t.Fatal("incorrect anonymous destination")
		}
	}
	getPage(t, q.app, "/submit?sub=admin", 404, session)
	getPage(t, q.app, "/anonymous?sub=unknown", 404, nil)
	getPage(t, q.app, "/submit?sub=music&sub=home", 400, session)

	form := url.Values{"byline": {"named"}, "title": {"New music"}, "text": {"Hello"}}
	q.r = httptest.NewRequest("POST", "/submit?sub=missing", nil)
	refused(t, q.submit(form, false))
	q.r = httptest.NewRequest("POST", "/submit?sub=music", nil)
	form.Set("sub", "home")
	refused(t, q.submit(form, false))
	form.Del("sub")
	must(t, q.submit(form, false))
	balance(t, s, "elena", q.User.Balance-4)
	thread := getPage(t, q.app, q.w.Header().Get("Location"), 200, nil).Body.String()
	if !strings.Contains(thread, `href="/submit?sub=music"`) || !strings.Contains(thread, `href="/s/music?show=comments"`) {
		t.Fatal("discussion links lost community")
	}
	readRSS(t, q.app, "/s/music/rss", 1)
	readRSS(t, q.app, "/rss", 0)
}

func TestCommunityComments(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	q := authorRequest(t, s, "operator", now)
	add := func(it *item) {
		t.Helper()
		_, err := s.insert(it, "operator", "", "", now)
		must(t, err)
	}
	story := &item{Sub: "music", content: content{Title: "Original"}}
	target := &item{Sub: "home", content: content{Title: "Duplicate"}}
	main := &item{content: content{Title: "Main story"}}
	add(main)
	add(&item{Root: main.ID, Parent: main.ID, content: content{Text: "Only on Home"}})
	add(story)
	add(target)
	add(&item{Root: target.ID, Parent: target.ID, content: content{Text: "Other discussion"}})
	var reply *item
	for range 129 {
		reply = &item{Root: story.ID, Parent: story.ID, content: content{Text: "In the community"}}
		add(reply)
	}
	check := func(sub string, count int) {
		t.Helper()
		key := s.prefix + "comments"
		if sub != "" {
			key += ":" + sub
		}
		n, err := redis.Int(s.do("ZCARD", key))
		must(t, err)
		if n != count {
			t.Fatalf("%s comments = %d, want %d", sub, n, count)
		}
	}
	checkHome := func() {
		t.Helper()
		check("", 1)
		body := getPage(t, q.app, "/comments", 200, nil).Body.String()
		if !strings.Contains(body, "Only on Home") || strings.Contains(body, "Other discussion") ||
			strings.Contains(body, "In the community") || strings.Contains(body, "/comments?page=2") {
			t.Fatal("Home Comments includes another community or has a spurious next page")
		}
		readRSS(t, q.app, "/comments/rss", 1)
	}
	checkHome()
	check("music", 129)
	// Older sites copied comments to their community but kept them in the
	// global feed. Also cover a missing index and a restart mid-upgrade.
	for _, sub := range []string{"music", "home"} {
		rows, err := redis.Int64s(s.do("ZRANGE", s.prefix+"comments:"+sub, 0, -1, "WITHSCORES"))
		must(t, err)
		for i := 0; i < len(rows); i += 2 {
			_, err = s.do("ZADD", s.prefix+"comments", rows[i+1], rows[i])
			must(t, err)
		}
	}
	_, err := s.do("SET", s.prefix+"upgrade:community-comments", "done")
	must(t, err)
	_, err = s.do("DEL", s.prefix+"comments:music")
	must(t, err)
	_, err = s.run(commentUpgrade)
	must(t, err)
	check("music", 128)
	must(t, s.upgrade(commentUpgrade))
	must(t, s.upgrade(commentUpgrade))
	checkHome()
	check("music", 129)
	check("home", 1)
	must(t, s.upgrade(profileCounts))
	user, err := s.lookup("operator")
	must(t, err)
	if user.Comments() != 131 {
		t.Fatalf("profile lost community comments during upgrade: %d", user.Comments())
	}
	body := getPage(t, q.app, "/s/music?show=comments", 200, nil).Body.String()
	if strings.Contains(body, "Other discussion") || strings.Count(body, "In the community") != feedSize ||
		!strings.Contains(body, `href="/s/music?page=2&amp;show=comments"`) ||
		!strings.Contains(body, `href="/s/music?show=comments" aria-current="page"`) {
		t.Fatal("community comments escaped their scope or lost pagination")
	}
	readRSS(t, q.app, "/s/music/comments/rss", rssLimit)
	_, err = s.run(moderate, "remove", now, "operator", reply.ID, "")
	must(t, err)
	check("music", 128)
	_, err = s.run(moderate, "merge", now, "operator", story.ID, "", target.ID)
	must(t, err)
	// Each pass processes at most 128 thread positions, including tombstones.
	must(t, s.finishModeration())
	must(t, s.finishModeration())
	getPage(t, q.app, "/card"+story.Link()+".png", 404, nil)
	getPage(t, q.app, "/card"+target.Link()+".png", 200, nil)
	check("music", 0)
	check("home", 129)
	_, err = s.run(moderate, "remove", now, "operator", target.ID, "")
	must(t, err)
	must(t, s.finishModeration())
	must(t, s.finishModeration())
	check("home", 0)
	checkHome()
	user, err = s.lookup("operator")
	must(t, err)
	if user.Comments() != 1 {
		t.Fatalf("profile still counts comments in a removed discussion: %d", user.Comments())
	}
}

func TestAnonymousPostingCommunity(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	q := authorRequest(t, s, "elena", now)
	form := url.Values{"byline": {"anonymous"}, "title": {"Notes"}, "text": {"Hello"}}
	q.r = httptest.NewRequest("POST", "/submit?sub=unknown", nil)
	refused(t, q.post("/submit", form))
	balance(t, s, "elena", q.User.Balance)
	q.r = httptest.NewRequest("POST", "/submit?sub=music", nil)
	must(t, q.post("/submit", form))
	balance(t, s, "elena", q.User.Balance-12)
	checkSpent(t, s, "elena", 0, false)
	readRSS(t, q.app, "/rss", 0)
	feed := getPage(t, q.app, "/s/music/rss", 200, nil).Body.String()
	if !strings.Contains(feed, "<dc:creator>anonymous-") || strings.Contains(feed, "elena") {
		t.Fatal("expected only an anonymous byline in the community feed")
	}
}

func TestHomeCommunities(t *testing.T) {
	s, now, key := moderatorFixture(t)
	story := &item{Sub: "music", content: content{Title: "Jazz & blues"}}
	_, err := s.insert(story, "alice", "", "", now)
	must(t, err)
	q := authorRequest(t, s, "david", now)
	must(t, q.login("david", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	const marker = `id="from-communities"`
	absent := func(path string) {
		t.Helper()
		html := getPage(t, q.app, path, 200, session).Body.String()
		if strings.Contains(html, marker) || strings.Contains(html, "home-communities-folded") {
			t.Fatalf("unexpected community suggestions on %s", path)
		}
	}
	absent("/")
	_, err = s.run(communities, "subscribe", now, "david", "home")
	must(t, err)
	absent("/") // Only an unfollowed community has a story.
	_, err = s.run(communities, "subscribe", now, "david", "music")
	must(t, err)
	w := getPage(t, q.app, "/", 200, session)
	main, section, ok := strings.Cut(w.Body.String(), marker)
	if !ok || strings.Contains(main, "Jazz &amp; blues") ||
		!strings.Contains(section, `href="`+story.Permalink()+`">Jazz &amp; blues</a>`) ||
		!strings.Contains(section, story.Permalink()+"#comments") ||
		!strings.Contains(section, `href="/following"`) ||
		!strings.Contains(section, "From your communities, 1 story") {
		t.Fatal("expected a separate, linked story below the main ranking")
	}
	if !strings.Contains(w.Header().Get("Content-Security-Policy"), scriptHash(homeFoldInit)) ||
		!strings.Contains(section, "<script>"+homeFoldInit+"</script>") {
		t.Fatal("fold script must match its CSP hash")
	}
	for _, path := range []string{"/?page=2", "/new", "/following", "/s/music", story.Permalink()} {
		absent(path)
	}
	if guest := getPage(t, q.app, "/", 200, nil).Body.String(); strings.Contains(guest, marker) || strings.Contains(guest, "Jazz &amp; blues") {
		t.Fatal("personalized stories leaked into guest Home")
	}
	q.Now = now + 72*60*60 - 1
	p := &page{request: q, Followed: []string{"music"}}
	must(t, p.homeCommunities())
	if len(p.CommunityStories) != 1 {
		t.Fatal("recent story expired too early")
	}
	q.Now++
	p = &page{request: q, Followed: []string{"music"}}
	must(t, p.homeCommunities())
	if len(p.CommunityStories) != 0 {
		t.Fatal("story should expire at the 72-hour boundary")
	}
	_, err = s.do("HSET", s.prefix+"i:"+num(story.ID), "off_top", 0)
	must(t, err)
	absent("/")
}

func TestHomeCommunitiesSelection(t *testing.T) {
	s := testStore(t)
	const now = 1000000
	const cutoff = now - 72*60*60
	write := func(command string, args ...any) {
		t.Helper()
		_, err := s.do(command, args...)
		must(t, err)
	}
	for i, sub := range []string{"music", "music", "music", "music", "games", "art", "books"} {
		id := int64(i + 1)
		write("ZADD", s.prefix+"new:"+sub, id, id)
		write("HSET", s.prefix+"i:"+num(id), "sub", sub, "status", "live", "time", now)
	}
	write("ZADD", s.prefix+"top:music", 30, 1, 20, 2, 10, 3)
	selectIDs := func(draw int, subs ...string) []int64 {
		t.Helper()
		args := redis.Args{s.prefix, cutoff, now, draw, 0, 0}.AddFlat(subs)
		c := s.primary.Get()
		defer c.Close()
		ids, err := redis.Int64s(homeCommunityIDs.Do(c, args...))
		must(t, err)
		return ids
	}
	checkDraws := func(want ...int64) {
		t.Helper()
		for draw, id := range want {
			if ids := selectIDs(draw, "music"); len(ids) != 1 || ids[0] != id {
				t.Fatalf("draw %d got %v, want story %d", draw, ids, id)
			}
		}
	}
	// The first three slots have weights 4, 2, 1. New adds one more.
	checkDraws(1, 1, 1, 1, 2, 2, 3, 4, 1)
	// New now leads Top. It must not get an extra chance.
	write("ZADD", s.prefix+"top:music", 40, 4)
	checkDraws(4, 4, 4, 4, 1, 1, 2, 4)
	write("HSET", s.prefix+"i:4", "off_top", 0)
	write("HSET", s.prefix+"i:1", "time", cutoff)
	write("HSET", s.prefix+"i:2", "status", "hidden")
	checkDraws(3, 3, 3)
	write("HSET", s.prefix+"i:3", "time", now+1)
	// Skipped communities use no slots. Stop before accessing the last feed.
	write("SET", s.prefix+"new:unused", "wrong type")
	if ids := selectIDs(0, "empty", "music", "books", "games", "art", "unused"); !slices.Equal(ids, []int64{7, 5, 6}) {
		t.Fatalf("expected the first three eligible communities in shuffled order, got %v", ids)
	}
}

func TestHomeCommunitiesRotation(t *testing.T) {
	s := testStore(t)
	const now = 3600 * 10000
	founder(t, s, "writer")
	subs := []string{"art", "games", "music", "science", "travel"}
	for _, sub := range subs {
		_, err := s.do("ZADD", s.prefix+"subs", now, sub)
		must(t, err)
		_, err = s.insert(&item{Sub: sub, content: content{Title: sub}}, "writer", "", "", now)
		must(t, err)
	}
	q := authorRequest(t, s, "writer", now)
	pick := func(reader string, at int64) string {
		t.Helper()
		q.User.Name, q.Now = reader, at
		p := &page{request: q, Followed: slices.Clone(subs)}
		must(t, p.homeCommunities())
		if !slices.Equal(subs, p.Followed) {
			t.Fatal("subscription order changed")
		}
		var chosen []string
		for _, story := range p.CommunityStories {
			chosen = append(chosen, story.Sub)
		}
		slices.Sort(chosen)
		if len(slices.Compact(chosen)) != 3 {
			t.Fatalf("expected three distinct communities, got %v", chosen)
		}
		return strings.Join(chosen, ",")
	}
	first := pick("alice", now)
	if first != pick("alice", now+3599) {
		t.Fatal("unchanged feeds rotated within the hour")
	}
	var rotated, personal bool
	for hour := int64(1); hour <= 8; hour++ {
		at := now + hour*3600
		a, b := pick("alice", at), pick("bruno", at)
		rotated = rotated || a != first
		personal = personal || a != b
	}
	if !rotated || !personal {
		t.Fatal("expected selection to depend on both hour and reader")
	}

	// Readers with a single subscription should get variety too.
	_, err := s.insert(&item{Sub: "music", content: content{Title: "Jazz"}}, "writer", "", "", now)
	must(t, err)
	seen := make(map[int64]bool)
	for hour := int64(0); hour < 24; hour++ {
		q.Now = now + hour*3600
		p := &page{request: q, Followed: []string{"music"}}
		must(t, p.homeCommunities())
		if len(p.CommunityStories) != 1 {
			t.Fatal("expected one story from the only subscription")
		}
		seen[p.CommunityStories[0].ID] = true
	}
	if len(seen) != 2 {
		t.Fatal("single community never rotated stories")
	}
}
