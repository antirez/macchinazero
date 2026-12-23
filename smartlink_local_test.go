package main

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestInternalLinkPublication(t *testing.T) {
	s := testStore(t)
	founder(t, s, "writer")
	q := authorRequest(t, s, "writer", time.Now().Unix())
	reader, err := newApp(s, q.origin)
	must(t, err)
	// Block outbound work and use up the writer's network budget.
	started, release := make(chan string, 20), make(chan struct{})
	q.linkHTTP = blockedPages(started, release)
	defer q.linkPool.jobs.Wait()
	defer close(release)
	for range 12 {
		if !q.allowLink() {
			t.Fatal("expected unused budget")
		}
	}
	original := &item{content: content{Title: "News <today> & tomorrow", Text: "Private draft history"}}
	_, err = s.insert(original, "writer", "", "", q.Now)
	must(t, err)
	const dest = "https://www.example.test/item/1/old_slug?show=new&since=0#c12"
	const legacy = "https://example.test/item/1"
	// Older posts keep their raw links even when another post links to the same page.
	source := &item{content: content{Title: "Source", Text: legacy}}
	_, err = s.insert(source, "writer", "", "", q.Now)
	must(t, err)
	edit := url.Values{"id": {"2"}, "version": {"0"}, "title": {source.Title}, "text": {legacy + " " + dest}}
	must(t, q.post("/edit", edit))
	read := func() string {
		t.Helper()
		return getPage(t, reader, source.Permalink(), 200, nil).Body.String()
	}
	first := read()
	if strings.Count(first, `class="smart-link"`) != 1 || !strings.Contains(first, `<bdi>News &lt;today&gt; &amp; tomorrow</bdi>`) ||
		!strings.Contains(first, `href="https://www.example.test/item/1/old_slug?show=new&amp;since=0#c12"`) ||
		!strings.Contains(first, `src="data:image/png;base64,`) || !strings.Contains(first, `>example.test</span>`) ||
		!strings.Contains(first, ">"+legacy+"</a>") || strings.Contains(first, "Private draft history") {
		t.Fatal("expected an immediate escaped title, local icon, original href and no copied text")
	}
	if read() != first || reader.cache.discussions.Hits != 1 {
		t.Fatal("expected a cached discussion")
	}
	stored, err := s.get(2, "")
	must(t, err)
	if len(stored.smart) != 1 || stored.smart[linkPage(dest)] != (smartLink{Local: "/item/1"}) {
		t.Fatalf("stored a copy of the destination: %+v", stored.smart)
	}
	must(t, q.post("/edit", url.Values{"id": {"1"}, "version": {"0"}, "title": {"New title"}}))
	if html := read(); !strings.Contains(html, "<bdi>New title</bdi>") || strings.Contains(html, "News &lt;today&gt;") {
		t.Fatal("cached title survived a rename")
	}
	must(t, q.post("/delete", url.Values{"id": {"1"}, "version": {"1"}, "confirm": {"yes"}}))
	if html := read(); strings.Contains(html, "New title") || strings.Contains(html, `class="smart-link"`) || !strings.Contains(html, "#c12</a>") {
		t.Fatal("cached title survived deletion or the link disappeared")
	}
	if len(started) != 0 || q.allowLink() {
		t.Fatal("unexpected external lookup")
	}
}

func TestInternalLinkTargets(t *testing.T) {
	s := testStore(t)
	founder(t, s, "writer")
	q := authorRequest(t, s, "writer", time.Now().Unix())
	_, err := s.do("ZADD", s.prefix+"subs", q.Now, "apple")
	must(t, err)
	_, err = s.do("ZADD", s.prefix+"proposals", q.Now, "pending")
	must(t, err)
	_, err = s.do("ZADD", s.prefix+"proposals", q.Now-proposalLifetime, "expired")
	must(t, err)
	q.linkHTTP = previewTransport(func(r *http.Request) *http.Response {
		t.Errorf("unexpected HTTP call to %v", r.URL)
		return &http.Response{StatusCode: 404, Body: http.NoBody}
	})
	const body = "https://example.test/ https://example.test/u/writer https://example.test/s/apple https://apple.example.test/ https://example.test/s/pending https://example.test/about https://example.test/s/expired https://example.test/u/absent"
	must(t, q.post("/submit", url.Values{"title": {"Test links"}, "text": {body}, "byline": {"named"}}))
	must(t, q.post("/comment", url.Values{"root": {"1"}, "parent": {"1"}, "text": {"https://example.test/item/1#comments"}, "comment_policy": {"1"}, "byline": {"named"}}))
	must(t, q.post("/comment", url.Values{"root": {"1"}, "parent": {"2"}, "text": {"https://www.example.test/item/1/test_links#c2 https://example.test/item/2 https://example.test/account https://www.example.test/replies https://apple.example.test/item/1 https://example.test/item/1/rss https://example.test/item/9000"}, "comment_policy": {"1"}, "byline": {"named"}}))
	q.linkPool.jobs.Wait()
	html := getPage(t, q.app, "/item/1/test_links", 200, nil).Body.String()
	if strings.Count(html, `class="smart-link"`) != 8 || strings.Count(html, "<bdi>/apple</bdi>") != 2 ||
		!strings.Contains(html, "<bdi>/pending</bdi>") || !strings.Contains(html, "<bdi>Macchina Zero</bdi>") ||
		!strings.Contains(html, "<bdi>writer</bdi>") || !strings.Contains(html, "<bdi>About</bdi>") ||
		strings.Count(html, "<bdi>Test links</bdi>") != 2 || !strings.Contains(html, ">apple.example.test</span>") {
		t.Fatalf("wrong local previews: %d", strings.Count(html, `class="smart-link"`))
	}
	if q.limit.readers["writer"] != nil {
		t.Fatal("internal links spent the outbound budget")
	}
	for _, entry := range readRSS(t, q.app, "/item/1/rss", 2) {
		if strings.Count(entry.Description, "<bdi>Test links</bdi>") != 1 {
			t.Fatal("missing local link in RSS")
		}
	}
}

func TestInternalLinkOrigin(t *testing.T) {
	origin, _ := url.Parse("https://example.test")
	for raw, want := range map[string]string{
		"https://example.test": "/", "https://EXAMPLE.test:443/item/1": "/item/1",
		"https://www.example.test/item/31/a_story": "/item/31",
		"https://apple.example.test/":              "/s/apple",
		"https://example.test/item/%31":            "", "https://example.test/item/01": "",
		"https://example.test/item/1?focus=x": "", "https://example.test:4443/item/1": "",
		"https://example.test/recover": "", "https://example.test/private": "", "https://example.test/u/not-a-user": "",
		"https://example.test.attacker.test/item/1": "", "https://unrelated.test/": "",
	} {
		u, err := url.Parse(raw)
		must(t, err)
		if got := internalTarget(u, origin); got != want {
			t.Errorf("%s: got %q want %q", raw, got, want)
		}
		if sameSiteHost(u.Hostname(), origin.Hostname()) && previewURL(u, origin.Hostname()) {
			t.Errorf("outbound requests allowed for %s", raw)
		}
	}
}

func TestInternalLinkMergeAndLanguage(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	q := authorRequest(t, s, "operator", now)
	for _, title := range []string{"Moved story", "Current discussion"} {
		_, err := q.insert(&item{content: content{Title: title, Text: "Body"}}, "operator", "", "", now)
		must(t, err)
	}
	body := "https://example.test/item/1#comments https://example.test/s/music?show=new https://example.test/u/alice?show=comments https://example.test/modlog?sub=music"
	must(t, q.post("/submit", url.Values{"title": {"Links"}, "text": {body}, "byline": {"named"}}))
	check := func(title string, l locale) {
		t.Helper()
		html := getPage(t, q.app, "/item/3/links", 200, nil).Body.String()
		for _, label := range []string{title, l.text("title.community_new", "/music"), l.text("title.comments_by", "alice"), l.text("title.moderation_log_for", "/music")} {
			if !strings.Contains(html, "<bdi>"+label+"</bdi>") {
				t.Errorf("missing link title %q", label)
			}
		}
	}
	check("Moved story", english)
	_, err := s.run(moderate, "merge", now, "operator", 1, "", 2)
	must(t, err)
	_, err = s.run(mergeBatch, 1)
	must(t, err)
	check("Current discussion", english)
	must(t, q.setLanguage(italian))
	check("Current discussion", italian)
}
