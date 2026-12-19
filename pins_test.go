package main

import (
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func pinForm(action, feed string, id, previous int64) url.Values {
	return url.Values{
		"decision": {action}, "feed": {feed}, "id": {num(id)},
		"previous": {num(previous)}, "version": {"0"},
	}
}

func TestPinnedPagination(t *testing.T) {
	s := testStore(t)
	founder(t, s, "editor")
	now := time.Now().Unix()
	q := authorRequest(t, s, "editor", now)
	const count = 2*feedSize + 1
	var order []int64
	for i := range count {
		it := &item{content: content{Title: "News " + num(int64(i))}}
		_, err := s.insert(it, "editor", "", "", now-int64(i))
		must(t, err)
		order = append(order, it.ID)
	}
	var previous int64
	for _, pin := range []int64{count, feedSize, feedSize + 1, 2 * feedSize, 1, 0} {
		f := pinForm("pin", "top", pin, previous)
		if pin == 0 {
			f = pinForm("unpin", "top", previous, previous)
		}
		q.w = httptest.NewRecorder()
		must(t, q.post("/review", f))
		previous = pin
		want := slices.Clone(order)
		if pin != 0 {
			copy(want[1:], order[:pin-1])
			want[0] = pin
		}
		var got []int64
		for n := int64(1); n <= 3; n++ {
			p := &page{request: q, Path: "/"}
			must(t, p.feed("top", n))
			if (n < 3) != (p.Next != "") || (n < 3 && len(p.Items) != feedSize) {
				t.Fatalf("pin %d page %d has %d stories and next %q", pin, n, len(p.Items), p.Next)
			}
			for _, it := range p.Items {
				got = append(got, it.ID)
			}
			for _, it := range p.Fresh {
				if it.ID == pin {
					t.Fatal("pin repeated in Just posted")
				}
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("pin %d: unexpected order %v", pin, got)
		}
		ranked, err := redis.Int64s(s.do("ZREVRANGE", s.prefix+"top", 0, -1))
		must(t, err)
		if !slices.Equal(ranked, order) {
			t.Fatal("pin altered the underlying ranking")
		}
	}
	balance(t, s, "editor", 4096-4*count)
}

func TestPinnedFeedback(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "editor")
	founder(t, s, "writer")
	_, err := s.run(communities, "propose", now, "editor", "design", 1)
	must(t, err)
	_, err = s.run(communities, "back", now, "writer", "design")
	must(t, err)
	story := &item{Sub: "design", content: content{Title: "Feedback"}}
	_, err = s.insert(story, "writer", "", "", now-14*86400)
	must(t, err)
	q := authorRequest(t, s, "editor", now)
	guest, err := newApp(s, "https://example.test")
	must(t, err)
	view := func(path string) string {
		t.Helper()
		w := httptest.NewRecorder()
		guest.ServeHTTP(w, httptest.NewRequest("GET", guest.origin+path, nil))
		if w.Code != 200 {
			t.Fatal(path, w.Code)
		}
		return w.Body.String()
	}
	pinned := func(path string) bool { return strings.Contains(view(path), "pin-badge") }
	comment := func() error {
		_, err := s.insert(&item{Root: story.ID, Parent: story.ID, content: content{Text: "Feedback"}}, "editor", "", "", now)
		return err
	}
	if pinned("/") || !strings.Contains(view(story.Permalink()), "discussion is closed") {
		t.Fatal("unexpected initial pin or open thread")
	}
	refused(t, comment())
	refused(t, q.decide(pinForm("pin", "top", story.ID, 0)))
	_, err = s.run(moderate, "pin", now, "editor", story.ID, "top", 0, 0)
	refused(t, err)
	must(t, q.decide(pinForm("pin", "top:design", story.ID, 0)))
	if strings.Contains(view("/"), story.Title) || strings.Contains(view("/new"), story.Title) ||
		!pinned("/s/design") || !pinned(story.Permalink()) || pinned("/s/design?show=new") ||
		pinned("/search?q=feedback") || strings.Contains(view(story.Permalink()), "discussion is closed") {
		t.Fatal("community pin did not stay in its own feed or keep the discussion open")
	}
	must(t, comment())
	_, err = s.run(votes, "up", now, "editor", story.ID)
	refused(t, err)
	must(t, q.decide(pinForm("unpin", "top:design", story.ID, story.ID)))
	refused(t, comment())
	if !strings.Contains(view(story.Permalink()), "discussion is closed") {
		t.Fatal("last unpin failed to restore the deadline")
	}
}

func TestPinGuardsAndCleanup(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "editor")
	founder(t, s, "writer")
	q := authorRequest(t, s, "editor", now)
	for _, title := range []string{"One", "Two", "Three", "Four"} {
		_, err := s.insert(&item{content: content{Title: title}}, "writer", "", "", now)
		must(t, err)
	}
	_, err := s.insert(&item{Root: 1, Parent: 1, content: content{Text: "Reply"}}, "writer", "", "", now)
	must(t, err)
	pin := func(id, previous int64) error {
		q.w = httptest.NewRecorder()
		return q.decide(pinForm("pin", "top", id, previous))
	}
	refused(t, pin(5, 0)) // A comment.
	refused(t, q.decide(pinForm("pin", "top:design", 1, 0)))
	must(t, pin(1, 0))
	must(t, pin(2, 1))
	refused(t, pin(3, 1))
	refused(t, q.decide(pinForm("unpin", "top", 1, 1)))
	refused(t, q.decide(pinForm("unpin", "top", 1, 2)))
	_, err = s.run(moderate, "edit", now, "writer", 2, "two", 0, "Edited", "edited")
	must(t, err)
	refused(t, q.decide(pinForm("unpin", "top", 2, 2))) // Stale version.
	must(t, pin(3, 2))
	refused(t, pin(2, 3)) // Stale title.
	_, err = s.run(moderate, "delete", now, "writer", 3, "three", 0)
	must(t, err)
	must(t, pin(1, 0))
	must(t, q.decide(url.Values{"decision": {"merge"}, "id": {"1"}, "target": {"4"}}))
	must(t, pin(4, 0))
	must(t, q.decide(url.Values{"decision": {"remove"}, "id": {"4"}}))
	_, err = s.do("HDEL", s.prefix+"u:editor", "mod")
	must(t, err)
	refused(t, pin(1, 0))
	f := pinForm("pin", "top", 2, 0)
	f.Set("version", "1")
	refused(t, q.decide(f)) // The loaded role is stale. Redis must reject it.
	q.User.Mod = false
	refused(t, q.decide(f))
	exists, err := redis.Bool(s.do("EXISTS", s.prefix+"pins"))
	must(t, err)
	if exists {
		t.Fatal("pin outlived its story")
	}
}

func TestJustPostedExpiry(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	q := authorRequest(t, s, "writer", now)
	for _, age := range []int64{0, 1, 2, 3, 4, 5, 600, 599} {
		_, err := s.insert(&item{content: content{Title: "Story " + num(age)}}, "writer", "", "", now-age)
		must(t, err)
	}
	for i := 0; i <= 1; i++ {
		w := httptest.NewRecorder()
		q.w = w
		must(t, q.read("/"))
		html := w.Body.String()
		if strings.Count(html, `aria-label="Dismiss just posted stories"`) != 1-i ||
			strings.Count(html, `data-published="8"`) != 1-i {
			t.Fatal("dismiss control must accompany the current shortcut")
		}
		if strings.Count(html, `data-fresh-for="1"`) != 1-i || strings.Count(html, "Just posted") != 1-i || strings.Count(html, `class="story"`) != 8 {
			t.Fatal("shortcut lifetime or regular ranking changed")
		}
		if strings.Count(html, "<script>"+justPostedInit+"</script>") != 1-i ||
			!strings.Contains(contentSecurityPolicy, scriptHash(justPostedInit)) {
			t.Fatal("the notice must filter dismissed stories inline under the site CSP")
		}
		q.Now++
	}
}

// Old installations indexed each community story twice. Exercise more
// than one batch and resume from a checkpoint after the first commit.
func TestHomeUpgrade(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	founder(t, s, "editor")
	q := authorRequest(t, s, "editor", now)
	_, err := s.run(communities, "propose", now, "editor", "design", 1)
	must(t, err)
	_, err = s.run(communities, "back", now, "writer", "design")
	must(t, err)
	home := &item{content: content{Title: "Home feedback"}}
	_, err = s.insert(home, "writer", "", "", now)
	must(t, err)
	var story *item
	const count = 130
	for i := range count {
		story = &item{Sub: "design", content: content{Title: "Typography " + num(int64(i))}}
		_, err := s.insert(story, "writer", "", "", now-count+int64(i))
		must(t, err)
		// In this fixture all publications are consecutive stories.
		for _, key := range []string{"new", "top", "rss:top"} {
			_, err = s.do("ZADD", s.prefix+key, story.ID, story.ID)
			must(t, err)
		}
		_, err = s.do("HSET", s.prefix+"i:"+num(story.ID), "rss:top", now)
		must(t, err)
	}
	_, err = s.do("HSET", s.prefix+"pins", "top", story.ID, "top:design", story.ID)
	must(t, err)
	cursor, err := s.run(homeUpgrade)
	must(t, err)
	if cursor == "done" {
		t.Fatal("expected a bounded first batch")
	}
	must(t, s.upgrade(homeUpgrade))
	must(t, q.decide(pinForm("pin", "top", home.ID, 0)))
	must(t, s.upgrade(homeUpgrade))
	// A later ranking change must never add the story back to Home.
	_, err = s.run(votes, "up", now, "editor", story.ID)
	must(t, err)
	_, err = s.run(votes, "settle", now+60)
	must(t, err)
	for _, key := range []string{"new", "top", "rss:top"} {
		ids, err := redis.Int64s(s.do("ZRANGE", s.prefix+key, 0, -1))
		must(t, err)
		if !slices.Equal(ids, []int64{home.ID}) {
			t.Fatalf("unexpected %s after upgrade: %v", key, ids)
		}
	}
	for _, path := range []string{"/", "/new"} {
		html := getPage(t, q.app, path, 200, nil).Body.String()
		if strings.Contains(html, "Typography") || !strings.Contains(html, home.Title) ||
			(path == "/" && !strings.Contains(html, "pin-badge")) {
			t.Fatalf("incorrect stories or pin on %s", path)
		}
	}
	for _, path := range []string{"/rss", "/top/rss"} {
		if readRSS(t, q.app, path, 1)[0].Title != home.Title {
			t.Fatal("missing Home RSS entry")
		}
	}
	for _, key := range []string{"new:design", "top:design"} {
		n, err := redis.Int(s.do("ZCARD", s.prefix+key))
		must(t, err)
		if n != count {
			t.Fatalf("lost community stories in %s", key)
		}
	}
	html := getPage(t, q.app, "/s/design", 200, nil).Body.String()
	if !strings.Contains(html, "pin-badge") || !strings.Contains(html, story.Title) || strings.Contains(html, home.Title) {
		t.Fatal("community lost its own pin or received a Home story")
	}
	readRSS(t, q.app, "/s/design/top/rss", rssLimit)
}

func TestJustPostedAlwaysOpensDiscussion(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "reader")
	q := authorRequest(t, s, "reader", now)
	for i := 0; i < 8; i++ {
		_, err := s.insert(&item{content: content{Title: "Story " + num(int64(i)), URL: "https://example.org/article"}}, "reader", "", "", now-int64(i))
		must(t, err)
	}
	for _, headline := range []string{"", "external", "comments"} {
		for _, newTab := range []bool{false, true} {
			q.User.Headline, q.User.NewTab = headline, newTab
			w := httptest.NewRecorder()
			q.w = w
			must(t, q.read("/"))
			_, rest, ok := strings.Cut(w.Body.String(), `class="fresh just-posted"`)
			strip, _, _ := strings.Cut(rest, "</div>")
			if !ok || !strings.Contains(strip, `href="/item/8/story_7"`) || strings.Contains(strip, "example.org") ||
				strings.Contains(strip, `target="_blank"`) {
				t.Errorf("wrong Just posted destination with %q, new tab %t", headline, newTab)
			}
		}
	}
}

func TestKeepOffTop(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "editor")
	founder(t, s, "writer")
	q := authorRequest(t, s, "editor", now)
	// Publish in decreasing time order. The last story on page one
	// also has a Just posted shortcut and an existing Top RSS entry.
	for i := 1; i <= feedSize+1; i++ {
		_, err := s.insert(&item{content: content{Title: "News " + num(int64(i))}}, "writer", "", "", now-int64(i))
		must(t, err)
	}
	const id = feedSize
	story, err := s.get(id, "")
	must(t, err)
	home := func() string { return getPage(t, q.app, "/", 200, nil).Body.String() }
	before := readRSS(t, q.app, "/top/rss", feedSize)
	if before[0].Title != story.Title || !strings.Contains(home(), `data-published="`+num(id)+`"`) {
		t.Fatal("expected the story in both Top RSS and Just posted")
	}
	// A story still on page two has no RSS position to restore.
	must(t, q.decide(pinForm("exclude", "top", id+1, 0)))
	if strings.Contains(home(), "News "+num(id+1)) {
		t.Fatal("excluded page-two story appeared in Just posted")
	}
	must(t, q.decide(pinForm("restore", "top", id+1, 0)))
	if !slices.Equal(readRSS(t, q.app, "/top/rss", feedSize), before) {
		t.Fatal("restoration published a story that never reached the front page")
	}
	_, err = s.run(votes, "up", now, "editor", id)
	must(t, err)
	must(t, q.post("/review", pinForm("exclude", "top", id, 0)))
	html := home()
	if strings.Contains(html, story.Title) || strings.Count(html, `class="story"`) != feedSize {
		t.Fatal("Top exclusion left a shortcut, a cached story or a gap")
	}
	after := readRSS(t, q.app, "/top/rss", feedSize)
	if after[0].Title != "News "+num(id+1) || !slices.Equal(after[1:], before[1:]) {
		t.Fatal("Top RSS did not replace the excluded story with the promoted one")
	}
	for _, path := range []string{"/new", "/search?q=news", story.Permalink(), "/rss"} {
		if !strings.Contains(getPage(t, q.app, path, 200, nil).Body.String(), story.Title) {
			t.Fatal("story missing from", path)
		}
	}
	_, err = s.insert(&item{Root: id, Parent: id, content: content{Text: "Still open"}}, "editor", "", "", now)
	must(t, err)
	_, err = s.run(votes, "settle", now+60)
	must(t, err)
	q.Now += 120
	p := page{request: q}
	must(t, p.feed("top", 1))
	if len(p.Items) != feedSize || p.Next != "" || strings.Contains(home(), story.Title) {
		t.Fatal("vote settlement or rank refresh brought back an excluded story")
	}
	must(t, q.decide(pinForm("restore", "top", id, 0)))
	must(t, p.feed("top", 1))
	if p.Items[0].ID != id || p.Items[0].Score != 1 || p.Items[0].Time != story.Time || p.Items[0].Count != 1 || p.Next == "" {
		t.Fatal("restoration lost rank, original age, votes, or discussion")
	}
	if got := readRSS(t, q.app, "/top/rss", feedSize+1); !slices.Equal(got[1:], before) {
		t.Fatal("restoring a story changed its RSS order, date or identity")
	}
}

func TestCommunityTopGuards(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	_, err := s.adminDecision("nominate", now, "alice", "music", "david", 0)
	must(t, err)
	_, err = s.adminDecision("approve", now, "bruno", "music", "david", 1)
	must(t, err)
	q := authorRequest(t, s, "david", now)
	for _, sub := range []string{"music", ""} {
		_, err = s.insert(&item{Sub: sub, content: content{Title: "Concert"}}, "operator", "", "", now)
		must(t, err)
	}
	_, err = s.insert(&item{Root: 1, Parent: 1, content: content{Text: "Reply"}}, "operator", "", "", now)
	must(t, err)
	const feed = "top:music"
	exclude := pinForm("exclude", feed, 1, 0)
	restore := pinForm("restore", feed, 1, 0)
	refused(t, q.decide(pinForm("exclude", "top", 2, 0)))
	refused(t, q.decide(pinForm("exclude", "top", 1, 0)))
	for _, op := range []string{"exclude", "restore"} {
		_, err = s.run(moderate, op, now, "david", 3, feed, 0, 0) // Comment.
		refused(t, err)
	}
	must(t, q.decide(pinForm("pin", feed, 1, 0)))
	refused(t, q.decide(exclude))
	refused(t, q.decide(pinForm("exclude", feed, 1, 1)))
	must(t, q.decide(pinForm("unpin", feed, 1, 1)))
	must(t, q.decide(exclude))
	refused(t, q.decide(exclude))
	refused(t, q.decide(pinForm("pin", feed, 1, 0)))
	_, err = s.run(moderate, "edit", now, "operator", 1, "concert", 0, "Encore", "encore")
	must(t, err)
	refused(t, q.decide(restore))
	restore.Set("version", "1")
	readRSS(t, q.app, "/s/music/top/rss", 0)
	readRSS(t, q.app, "/s/music/rss", 1)
	readRSS(t, q.app, "/top/rss", 1)
	must(t, q.decide(restore))
	refused(t, q.decide(restore))
	readRSS(t, q.app, "/s/music/top/rss", 1)
	log := getPage(t, q.app, "/modlog?sub=music", 200, nil).Body.String()
	if strings.Count(log, "off Top") != 1 || strings.Count(log, "back on Top") != 1 ||
		strings.Contains(getPage(t, q.app, "/modlog", 200, nil).Body.String(), "off Top") {
		t.Fatal("incorrect scope or duplicate moderation log entries")
	}
	_, err = s.adminDecision("remove", now, "alice", "music", "david", 2)
	must(t, err)
	_, err = s.adminDecision("approve", now, "bruno", "music", "david", 3)
	must(t, err)
	exclude.Set("version", "1")
	refused(t, q.decide(exclude)) // Redis must reject the stale moderator session.
}
