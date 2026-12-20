package main

import (
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Use separate workers sharing only Redis. Freeze the reader's clock so a
// slow test cannot turn a missing invalidation into a successful TTL miss.
func TestGuestCacheScopes(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	writer := authorRequest(t, s, "operator", now)
	reader, err := newApp(s, writer.origin)
	must(t, err)
	publish := func(it *item) {
		t.Helper()
		_, err := writer.insert(it, "operator", "", "", now)
		must(t, err)
	}
	first := &item{content: content{Title: "First"}}
	second := &item{content: content{Title: "Second"}}
	other := &item{Sub: "music", content: content{Title: "Other"}}
	publish(first)
	publish(second)
	publish(other)

	paths := []string{"/", "/new", "/comments", "/rss", "/top/rss", "/comments/rss",
		"/s/music/rss", "/s/music/top/rss", "/s/music/comments/rss",
		first.Permalink(), second.Permalink(), other.Permalink(), "/item/1/rss", "/item/2/rss", "/item/3/rss"}
	read := func(path string) string {
		t.Helper()
		w := httptest.NewRecorder()
		q := &request{app: reader, r: httptest.NewRequest("GET", path, nil), w: w, Now: now, source: "reader"}
		must(t, q.handle())
		if w.Code != 200 {
			t.Fatalf("%s returned %d", path, w.Code)
		}
		return w.Body.String()
	}
	for _, path := range paths {
		read(path)
	}
	check := func(changed ...string) {
		t.Helper()
		want := make(map[string]bool)
		for _, path := range changed {
			want[path] = true
		}
		for _, path := range paths {
			before := *reader.cache.stats(path)
			expect := before
			if want[path] {
				expect.Changed++
			} else {
				expect.Hits++
			}
			read(path)
			if after := *reader.cache.stats(path); after != expect {
				t.Errorf("%s: want %+v, got %+v", path, expect, after)
			}
		}
	}
	check()
	publish(&item{Sub: "music", content: content{Title: "Community story"}})
	check("/s/music/rss", "/s/music/top/rss")
	reply := &item{Root: first.ID, Parent: first.ID, content: content{Text: "Original reply"}}
	publish(reply)
	affected := []string{first.Permalink(), "/item/1/rss", "/comments", "/comments/rss"}
	check(affected...)
	_, err = writer.run(votes, "love", now, "alice", reply.ID)
	must(t, err)
	_, err = writer.run(votes, "up", now, "alice", first.ID)
	must(t, err)
	_, err = writer.run(votes, "settle", now+60)
	must(t, err)
	check()

	act := func(op string, id int64, extra ...any) {
		t.Helper()
		args := []any{op, now, "operator", id}
		_, err := writer.run(moderate, append(args, extra...)...)
		must(t, err)
	}
	act("edit", reply.ID, "", 0, "Updated reply", "")
	check(affected...)
	for _, path := range affected {
		if !strings.Contains(read(path), "Updated reply") {
			t.Fatal("edit missing from", path)
		}
	}
	act("remove", reply.ID, "")
	check(affected...)
	for _, path := range affected {
		if strings.Contains(read(path), "Updated reply") {
			t.Fatal("hidden text in", path)
		}
	}
	act("unhide", reply.ID, first.ID, 1)
	check(affected...)
	for _, path := range affected {
		if !strings.Contains(read(path), "Updated reply") {
			t.Fatal("restored edit missing from", path)
		}
	}
	act("pin", first.ID, "top", 0, 0)
	check("/", "/top/rss", first.Permalink(), "/item/1/rss")
	act("pin", second.ID, "top", first.ID, 0)
	check("/", "/top/rss", first.Permalink(), "/item/1/rss", second.Permalink(), "/item/2/rss")
	act("exclude", first.ID, "top", second.ID, 0)
	check("/", "/top/rss")
	act("restore", first.ID, "top", second.ID, 0)
	check("/", "/top/rss")
	// The same slug survives this edit. All three feeds carry the title.
	act("edit", first.ID, "first", 0, "First!", "first")
	check("/", "/new", "/comments", "/rss", "/top/rss", "/comments/rss", first.Permalink(), "/item/1/rss")
	_, err = writer.adminDecision("nominate", now, "operator", "", "david", 0)
	must(t, err)
	check(paths...)
	if len(reader.cache.pages) != len(paths) {
		t.Fatal("retained superseded versions")
	}
}

func TestGuestCacheMergeBatches(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	a, err := newApp(s, "https://example.test")
	must(t, err)
	add := func(it *item) {
		_, err := s.insert(it, "operator", "", "", now)
		must(t, err)
	}
	from := &item{Sub: "music", content: content{Title: "From"}}
	to := &item{content: content{Title: "To"}}
	add(from)
	add(to)
	for i := range 129 {
		add(&item{Root: from.ID, Parent: from.ID, content: content{Text: "Batch reply " + num(int64(i))}})
	}
	getPage(t, a, from.Permalink(), 200, nil)
	readRSS(t, a, from.Link()+"/rss", rssLimit)
	readRSS(t, a, "/s/music/comments/rss", rssLimit)
	_, err = s.run(moderate, "merge", now, "operator", from.ID, "", to.ID)
	must(t, err)
	getPage(t, a, from.Permalink(), 303, nil)
	getPage(t, a, from.Link()+"/rss", 301, nil)
	readRSS(t, a, "/s/music/comments/rss", 0)
	for i, want := range []string{"more", "done"} {
		before := getPage(t, a, to.Permalink(), 200, nil).Body.String()
		readRSS(t, a, to.Link()+"/rss", min(i*128, rssLimit))
		readRSS(t, a, "/comments/rss", min(i*128, rssLimit))
		state, err := s.run(mergeBatch, from.ID)
		must(t, err)
		after := getPage(t, a, to.Permalink(), 200, nil).Body.String()
		if state != want || before == after || strings.Count(after, "Batch reply ") != 128+i {
			t.Fatalf("batch %d left stale discussion", i)
		}
		for _, path := range []string{to.Link() + "/rss", "/comments/rss"} {
			if got := readRSS(t, a, path, rssLimit)[0].Description; !strings.Contains(got, "Batch reply "+num(int64(127+i))) {
				t.Fatalf("batch %d left stale %s", i, path)
			}
		}
	}
}

func TestGuestCacheLanguage(t *testing.T) {
	s := testStore(t)
	a, err := newApp(s, "https://example.test")
	must(t, err)
	// Model readers with the same revision and different settings reads
	// during a switch. Keep all other inputs, including expiry, fixed.
	for _, settings := range [][2]string{{"en", "UTC"}, {"it", "UTC"}, {"it", "Europe/Rome"}, {"en", "Europe/Rome"}} {
		code, zone := settings[0], settings[1]
		_, err := s.do("SET", s.prefix+"language", code)
		must(t, err)
		_, err = s.do("SET", s.prefix+"timezone", zone)
		must(t, err)
		w := httptest.NewRecorder()
		q := &request{app: a, r: httptest.NewRequest("GET", "/", nil), w: w, Now: 42, source: "reader"}
		must(t, q.handle())
		if w.Header().Get("Content-Language") != code || !strings.Contains(w.Body.String(), `<html lang="`+code+`"`) {
			t.Fatalf("cached response in the wrong language for %s", code)
		}
		if !strings.Contains(w.Body.String(), `data-timezone="`+zone+`"`) {
			t.Fatalf("cached response in the wrong time zone for %s", zone)
		}
	}
}

func TestGuestCacheOrdering(t *testing.T) {
	var pc pageCache
	old := cacheRead{path: "/new"}
	current := cacheRead{path: "/new", rev: revision{local: 1}}
	pc.put(old, 10, []byte("before"))
	if pc.lookup(&current, 11) != nil {
		t.Fatal("stale revision hit")
	}
	pc.put(current, 11, []byte("after"))
	pc.put(old, 11, []byte("late"))
	if got := string(pc.lookup(&current, 12)); got != "after" || pc.size != 5 {
		t.Fatal("late render replaced a newer response", got)
	}
	if pc.lookup(&current, 11+cacheTTL) != nil {
		t.Fatal("expired cache hit")
	}
	pc.put(current, 11+cacheTTL, []byte("fresh"))
	stats := pc.listings
	if stats.Hits != 1 || stats.Cold != 2 || stats.Changed != 1 || stats.Expired != 1 {
		t.Fatal("wrong cache counters", stats)
	}
	for i := range cacheLimit + 1 {
		pc.put(cacheRead{path: "/item/" + num(int64(i))}, 18, []byte("a"))
	}
	if len(pc.pages) != cacheLimit || pc.size > cacheLimit+4 {
		t.Fatal("page bound exceeded")
	}
	for i := range 5 {
		pc.put(cacheRead{path: "/item/" + num(int64(i))}, 19, make([]byte, maxCachedPage))
	}
	if pc.size > cacheBudget {
		t.Fatal("byte bound exceeded")
	}
}

func TestGuestCacheChecksRedis(t *testing.T) {
	s := testStore(t)
	a, err := newApp(s, "https://example.test")
	must(t, err)
	getPage(t, a, "/", 200, nil)
	getPage(t, a, "/top/rss", 200, nil)
	source := a.sourceID(net.ParseIP("192.0.2.1"), time.Now().Unix())
	_, err = s.do("SET", s.prefix+"blocked:"+source, 1)
	must(t, err)
	for _, path := range []string{"/", "/top/rss"} {
		getPage(t, a, path, 429, nil)
	}
	_, err = s.do("DEL", s.prefix+"blocked:"+source)
	must(t, err)
	_, err = s.do("SET", s.prefix+"feed-revisions", "wrong type")
	must(t, err)
	for _, path := range []string{"/", "/top/rss"} {
		getPage(t, a, path, 503, nil)
	}
	if a.cache.listings.Hits != 0 || a.cache.rss.Hits != 0 {
		t.Fatal("served a hit despite failed checks")
	}
}

// Measure a warm request including Redis admission and revision reads,
// excluding network delivery and the copy into a response recorder.
func BenchmarkGuestHit(b *testing.B) {
	a, story, now := discussionFixture(b, 200)
	for name, path := range map[string]string{"Listings": "/", "Discussion": story.Permalink()} {
		b.Run(name, func(b *testing.B) {
			w := httptest.NewRecorder()
			w.Body = nil
			r := httptest.NewRequest("GET", a.origin+path, nil)
			q := request{app: a, r: r, w: w, Now: now, source: "reader"}
			first := q
			must(b, first.handle())
			if w.Code != 200 || a.cache.pages[path].body == nil {
				b.Fatal("no entry")
			}
			b.ReportAllocs()
			for b.Loop() {
				req := q
				if err := req.handle(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
