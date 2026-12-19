package main

import (
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func getPage(t *testing.T, a *app, path string, status int, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("GET", a.origin+path, nil)
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s returned %d, want %d", path, w.Code, status)
	}
	return w
}

func readRSS(t *testing.T, a *app, path string, count int) []rssItem {
	t.Helper()
	w := getPage(t, a, path, 200, nil)
	var feed rssDocument
	must(t, xml.Unmarshal(w.Body.Bytes(), &feed))
	if feed.Version != "2.0" || len(feed.Items) != count ||
		!strings.Contains(w.Body.String(), `<atom:link href="`+a.origin+path+`"`) {
		t.Fatalf("unexpected feed at %s (%d entries)", path, len(feed.Items))
	}
	return feed.Items
}

func TestPublicRSS(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	key := founder(t, s, "reader")
	founder(t, s, "writer")
	q := authorRequest(t, s, "reader", now)
	must(t, q.login("reader", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	_, err := s.run(communities, "propose", now, "reader", "rss", 1)
	must(t, err)
	_, err = s.run(communities, "back", now, "writer", "rss")
	must(t, err)
	story := &item{Sub: "rss", content: content{Title: "Città & <news>", URL: "https://example.org/?a=x&b=2", Text: "<script>alert(1)</script> **hello**"}}
	_, err = s.insert(story, "writer", "", "", now)
	must(t, err)
	comment := &item{Root: story.ID, Parent: story.ID, content: content{Text: "A reply"}}
	_, err = s.insert(comment, "writer", "", "", now)
	must(t, err)

	readRSS(t, q.app, "/rss", 0)
	readRSS(t, q.app, "/top/rss", 0)
	for _, path := range []string{"/s/rss/rss", "/s/rss/top/rss"} {
		entry := readRSS(t, q.app, path, 1)[0]
		if entry.Title != story.Title || entry.Link != story.URL || entry.Comments != q.origin+story.Link() ||
			!entry.GUID.Permalink || entry.GUID.Value != entry.Comments || strings.Contains(entry.Description, "<script>") ||
			!strings.Contains(entry.Description, "&lt;script&gt;") || !strings.Contains(entry.Description, "<strong>hello</strong>") {
			t.Fatalf("unsafe or inaccurate entry: %+v", entry)
		}
	}
	public := getPage(t, q.app, "/s/rss/rss", 200, nil)
	signed := getPage(t, q.app, "/s/rss/rss", 200, session)
	tag := signed.Header().Get("ETag")
	if tag == "" || len(signed.Result().Cookies()) != 0 || public.Body.String() != signed.Body.String() ||
		!strings.Contains(public.Body.String(), "<dc:creator>writer</dc:creator>") ||
		!strings.HasPrefix(public.Header().Get("Content-Type"), "application/rss+xml") {
		t.Fatal("RSS depends on login or lacks feed metadata")
	}
	r := httptest.NewRequest("GET", q.origin+"/s/rss/rss", nil)
	r.Header.Set("If-None-Match", tag)
	w := httptest.NewRecorder()
	q.ServeHTTP(w, r)
	if w.Code != 304 || w.Body.Len() != 0 {
		t.Fatal("conditional feed request did not return 304")
	}
	getPage(t, q.app, "/s/missing/rss", 404, nil)
	getPage(t, q.app, "/item/"+num(comment.ID)+"/rss", 404, nil)
	if !strings.Contains(getPage(t, q.app, "/s/rss", 200, nil).Body.String(), "/s/rss/rss") {
		t.Fatal("community named rss lost its HTML page")
	}

	before := readRSS(t, q.app, story.Link()+"/rss", 1)[0]
	readRSS(t, q.app, "/comments/rss", 0)
	if before.Link != q.origin+comment.Link() || before.GUID.Permalink || before != readRSS(t, q.app, "/s/rss/comments/rss", 1)[0] {
		t.Fatal("thread and community feeds disagree")
	}
	target := &item{content: content{Title: "Merged discussion"}}
	_, err = s.insert(target, "writer", "", "", now)
	must(t, err)
	_, err = s.run(moderate, "merge", now, "reader", story.ID, "", target.ID)
	must(t, err)
	must(t, s.finishModeration())
	redirect := getPage(t, q.app, story.Link()+"/rss", 301, nil)
	if redirect.Header().Get("Location") != target.Link()+"/rss" {
		t.Fatal("wrong feed redirect")
	}
	readRSS(t, q.app, "/s/rss/comments/rss", 0)
	after := readRSS(t, q.app, "/comments/rss", 1)[0]
	comment.Root = target.ID
	if after.GUID != before.GUID || after.Link != q.origin+comment.Link() || after != readRSS(t, q.app, target.Link()+"/rss", 1)[0] {
		t.Fatal("merge lost a reply or changed its identity")
	}
	_, err = s.run(moderate, "remove", now, "reader", target.ID, "")
	must(t, err)
	for _, path := range []string{"/comments/rss", "/top/rss", "/rss", "/s/rss/rss", "/s/rss/top/rss"} {
		readRSS(t, q.app, path, 0)
	}
	getPage(t, q.app, target.Link()+"/rss", 404, nil)
}

func TestFrontPageArrivals(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	founder(t, s, "editor")
	q := authorRequest(t, s, "editor", now)
	// Publish in decreasing timestamp order so the final stories start
	// below the first page. Their submission dates predate promotion.
	for i := 1; i <= feedSize+3; i++ {
		_, err := s.insert(&item{content: content{Title: num(int64(i))}}, "writer", "", "", now-int64(i))
		must(t, err)
	}
	readRSS(t, q.app, "/top/rss", feedSize)
	const last = feedSize + 1
	_, err := s.run(moderate, "pin", now, "editor", last, "top", 0, 0)
	must(t, err)
	_, err = s.run(moderate, "unpin", now, "editor", last, "top", last, 0)
	must(t, err)
	_, err = s.run(votes, "up", now, "editor", last+1)
	must(t, err)
	readRSS(t, q.app, "/top/rss", feedSize+1)
	_, err = s.run(votes, "settle", now+60)
	must(t, err)
	first := readRSS(t, q.app, "/top/rss", feedSize+2)[0]
	if first.Title != num(last+1) || first.Date != time.Unix(now+60, 0).UTC().Format(time.RFC1123Z) {
		t.Fatalf("wrong first appearance: %+v", first)
	}
	// The first two removals promote stories already seen. The third
	// exposes the last unseen story at the bottom of the front page.
	for id := 1; id <= 3; id++ {
		_, err = s.run(moderate, "remove", now+61, "editor", id, "")
		must(t, err)
	}
	if readRSS(t, q.app, "/top/rss", feedSize)[0].Title != num(last+2) {
		t.Fatal("missed promoted story")
	}
	for i := 0; i < rssLimit; i++ {
		_, err = s.insert(&item{content: content{Title: "New"}}, "writer", "", "", now+62)
		must(t, err)
	}
	_, err = s.run(moderate, "pin", now+63, "editor", last, "top", 0, 0)
	must(t, err)
	length, err := redis.Int(s.do("ZCARD", s.prefix+"rss:top"))
	must(t, err)
	if length != rssLimit || readRSS(t, q.app, "/top/rss", rssLimit)[0].Title != "New" {
		t.Fatal("history unbounded or a second appearance was syndicated again")
	}
}

func TestStoryPreferencesAndOPML(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	key := founder(t, s, "reader")
	q := authorRequest(t, s, "reader", now)
	must(t, q.login("reader", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	story := &item{content: content{Title: "Story", URL: "https://example.org/path"}}
	_, err := s.insert(story, "reader", "", "", now)
	must(t, err)
	defaultLink := `href="` + story.URL + `">Story</a>`
	if !strings.Contains(getPage(t, q.app, "/", 200, session).Body.String(), defaultLink) {
		t.Fatal("default title changed")
	}
	checkSettings := func(path, headline, tab string, saved bool) {
		t.Helper()
		body := getPage(t, q.app, path, 200, session).Body.String()
		if !strings.Contains(body, `name="headline" value="`+headline+`" checked`) ||
			!strings.Contains(body, `name="tab" value="`+tab+`" checked`) ||
			strings.Contains(body, `role="status">Saved</span>`) != saved {
			t.Fatal("story link controls do not reflect the saved preferences")
		}
	}
	checkSettings("/account", "external", "same", false)
	form := url.Values{"headline": {"comments"}, "tab": {"invalid"}}
	refused(t, q.post("/account/links", form))
	form.Set("tab", "new")
	must(t, q.post("/account/links", form))
	if q.w.Header().Get("Location") != "/account?saved=links#story-links" {
		t.Fatal("saving did not return to story links")
	}
	checkSettings("/account?saved=links", "comments", "new", true)
	checkSettings("/account", "comments", "new", false)
	thread := getPage(t, q.app, story.Permalink(), 200, session).Body.String()
	if !strings.Contains(thread, `href="`+story.Permalink()+`">Story</a>`) ||
		!strings.Contains(thread, `class="story-source" href="`+story.URL+`" rel="ugc nofollow noreferrer noopener" target="_blank"`) ||
		!strings.Contains(getPage(t, q.app, "/", 200, nil).Body.String(), defaultLink) {
		t.Fatal("title or source preferences incorrect or visible to guests")
	}
	_, err = s.do("ZADD", s.prefix+"subs", now, "apple", now, "linux")
	must(t, err)
	_, err = s.run(communities, "subscribe", now, "reader", "apple")
	must(t, err)
	getPage(t, q.app, "/following.opml", 303, nil)
	w := getPage(t, q.app, "/following.opml", 200, session)
	var doc opmlDocument
	must(t, xml.Unmarshal(w.Body.Bytes(), &doc))
	if len(doc.Feeds) != 1 || doc.Feeds[0].XML != q.origin+"/s/apple/rss" ||
		w.Header().Get("Cache-Control") != "private, no-store" || strings.Contains(w.Body.String(), session.Value) {
		t.Fatal("OPML export not private or contains more than subscribed public feeds")
	}
}

func TestExternalOnlyStoryLinks(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	key := founder(t, s, "reader")
	q := authorRequest(t, s, "reader", now)
	must(t, q.login("reader", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	view := func(path string) string { return getPage(t, q.app, path, 200, session).Body.String() }
	settings := view("/account")
	if !strings.Contains(settings, "<legend>Open external links in</legend>") || strings.Contains(settings, `name="external_only"`) {
		t.Fatal("tab preference should apply only to external links without a separate checkbox")
	}
	story := &item{content: content{Title: "Article", URL: "https://example.org/article"}}
	_, err := s.insert(story, "reader", "", "", now)
	must(t, err)
	// Existing accounts with the old checkbox unchecked keep their tab choice.
	_, err = s.do("HSET", s.prefix+"u:reader", "headline", "comments", "tab", "new", "tab_external_only", "0")
	must(t, err)
	thread := view(story.Permalink())
	if !strings.Contains(thread, `href="`+story.Permalink()+`">Article</a>`) ||
		!strings.Contains(thread, `href="`+story.URL+`" rel="ugc nofollow noreferrer noopener" target="_blank"`) {
		t.Fatal("the discussion should stay in this tab while its source opens in a new tab")
	}
	form := url.Values{"headline": {"external"}, "tab": {"new"}}
	must(t, q.post("/account/links", form))
	if !strings.Contains(view("/"), `href="`+story.URL+`" target="_blank">Article</a>`) {
		t.Fatal("the external title should open in a new tab")
	}
	localStory := &item{content: content{Title: "Community", URL: "https://music.example.test/"}}
	_, err = s.insert(localStory, "reader", "", "", now)
	must(t, err)
	thread = view(localStory.Permalink())
	if !strings.Contains(thread, `href="`+localStory.URL+`">Community</a>`) ||
		!strings.Contains(thread, `class="story-source" href="`+localStory.URL+`" rel="ugc nofollow noreferrer noopener" title=`) {
		t.Fatal("same-site story titles and source links should stay in the current tab")
	}
	q = authorRequest(t, s, "reader", now)
	p := &page{request: q}
	for _, local := range []string{"/item/1", q.origin + "/about", "https://WWW.example.test/", "https://music.example.test.:443/"} {
		if p.NewTabFor(local) {
			t.Errorf("same-site destination opened in a new tab: %s", local)
		}
	}
	if !p.NewTabFor("https://anotherexample.test/") {
		t.Fatal("a hostname suffix alone is not a site match")
	}
	must(t, q.exportAccount(url.Values{"key": {key}}))
	data := q.w.(*httptest.ResponseRecorder).Body.String()
	if !strings.Contains(data, `"NewTab":true`) || strings.Contains(data, "NewTabExternalOnly") {
		t.Fatal("account export should include only the current tab preference")
	}
	form.Set("tab", "same")
	must(t, q.post("/account/links", form))
	thread = view(story.Permalink())
	if !strings.Contains(thread, `href="`+story.URL+`">Article</a>`) ||
		!strings.Contains(thread, `class="story-source" href="`+story.URL+`" rel="ugc nofollow noreferrer noopener" title=`) {
		t.Fatal("same tab should apply to both the external title and source link")
	}
}

func TestStoryDomainLinks(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "reader")
	q := authorRequest(t, s, "reader", now)
	story := &item{content: content{Title: "Article", URL: "https://www.example.org/article"}}
	local := &item{content: content{Title: "Community", URL: q.origin + "/s/music"}}
	for _, it := range []*item{story, local} {
		_, err := s.insert(it, "reader", "", "", now)
		must(t, err)
	}
	feed := func(headline string, newTab bool) string {
		t.Helper()
		q.User.Headline, q.User.NewTab = headline, newTab
		w := httptest.NewRecorder()
		q.w = w
		must(t, q.read("/"))
		return w.Body.String()
	}
	if html := feed("external", true); !strings.Contains(html, `<span class="domain">example.org</span>`) || strings.Contains(html, `<a class="domain"`) {
		t.Fatal("the domain should remain plain text when the title already opens the article")
	}
	for _, newTab := range []bool{false, true} {
		html := feed("comments", newTab)
		target := ""
		if newTab {
			target = ` target="_blank"`
		}
		if !strings.Contains(html, `class="headline" href="`+story.Permalink()+`">Article</a>`) ||
			!strings.Contains(html, `class="domain" href="`+story.URL+`" rel="ugc nofollow noreferrer noopener"`+target+`>example.org`+string(icon("external"))+`</a>`) ||
			!strings.Contains(html, `class="domain" href="`+local.URL+`" rel="ugc nofollow noreferrer noopener">example.test`+string(icon("external"))+`</a>`) {
			t.Errorf("incorrect listing title or domain links with new tab %t", newTab)
		}
	}
}

func TestSeedExistingFrontPages(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	_, err := s.do("ZADD", s.prefix+"subs", now, "apple")
	must(t, err)
	story := &item{Sub: "apple", content: content{Title: "Existing story"}}
	_, err = s.insert(story, "writer", "", "", now)
	must(t, err)
	home := &item{content: content{Title: "Home story"}}
	_, err = s.insert(home, "writer", "", "", now)
	must(t, err)
	// Model an installation that predates RSS.
	_, err = s.do("DEL", s.prefix+"rss:top", s.prefix+"rss:top:apple", s.prefix+"rss:seq")
	must(t, err)
	_, err = s.do("HDEL", s.prefix+"i:"+num(story.ID), "rss:top:apple")
	must(t, err)
	_, err = s.do("HDEL", s.prefix+"i:"+num(home.ID), "rss:top")
	must(t, err)
	for i := 0; i < 2; i++ {
		result, err := s.run(topStories, "seed", 0)
		must(t, err)
		if result != "done" {
			t.Fatal("seed did not finish")
		}
	}
	seq, err := redis.Int(s.do("GET", s.prefix+"rss:seq"))
	must(t, err)
	if seq != 2 {
		t.Fatal("seed lost or repeated a first appearance")
	}
	q := authorRequest(t, s, "writer", now)
	for _, path := range []string{"/top/rss", "/s/apple/top/rss"} {
		if got := readRSS(t, q.app, path, 1)[0].Date; got != time.Unix(now, 0).UTC().Format(time.RFC1123Z) {
			t.Fatalf("seed invented a publication date: %s", got)
		}
	}
}
