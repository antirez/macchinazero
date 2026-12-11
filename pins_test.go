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
	if pinned("/") || !strings.Contains(view(story.Link()), "discussion is closed") {
		t.Fatal("unexpected initial pin or open thread")
	}
	refused(t, comment())
	refused(t, q.decide(pinForm("pin", "top", story.ID, 0)))
	_, err = s.run(moderate, "pin", now, "editor", story.ID, "top", 0, 0)
	refused(t, err)
	must(t, q.decide(pinForm("pin", "top:design", story.ID, 0)))
	if strings.Contains(view("/"), story.Title) || strings.Contains(view("/new"), story.Title) ||
		!pinned("/s/design") || !pinned(story.Link()) || pinned("/s/design?show=new") ||
		pinned("/search?q=feedback") || strings.Contains(view(story.Link()), "discussion is closed") {
		t.Fatal("community pin did not stay in its own feed or keep the discussion open")
	}
	must(t, comment())
	_, err = s.run(votes, "up", now, "editor", story.ID)
	refused(t, err)
	must(t, q.decide(pinForm("unpin", "top:design", story.ID, story.ID)))
	refused(t, comment())
	if !strings.Contains(view(story.Link()), "discussion is closed") {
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
	refused(t, pin(2, 0)) // Stale title.
	must(t, pin(3, 0))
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
		for _, blank := range []bool{false, true} {
			q.User.Headline, q.User.NewTab = headline, blank
			w := httptest.NewRecorder()
			q.w = w
			must(t, q.read("/"))
			_, rest, ok := strings.Cut(w.Body.String(), `class="fresh just-posted"`)
			strip, _, _ := strings.Cut(rest, "</div>")
			if !ok || !strings.Contains(strip, `href="/item/8"`) || strings.Contains(strip, "example.org") ||
				strings.Contains(strip, `target="_blank"`) != blank || strings.Contains(strip, `rel="noopener"`) != blank {
				t.Errorf("wrong Just posted destination with %q, new tab %t", headline, blank)
			}
		}
	}
}
