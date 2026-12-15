package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestStorySlug(t *testing.T) {
	for title, want := range map[string]string{
		"La programmazione è\u00a0ormai risolta?": "la_programmazione_e_ormai_risolta",
		"  L’IA e l’Italia: 2026!":                "l_ia_e_l_italia_2026",
		"È É ì Ò Ù e\u0300":                       "e_e_i_o_u_e",
		"🎈":                                       "", "RSS!": "", "3D / Go 1.27": "3d_go_1_27",
		strings.Repeat("x", 81):         strings.Repeat("x", 80),
		"Go " + strings.Repeat("x", 78): "go",
		strings.Repeat("a", 80) + " b":  strings.Repeat("a", 80),
	} {
		if got := storySlug(title); got != want {
			t.Errorf("%q became %q, want %q", title, got, want)
		}
	}
}

func FuzzStoryPermalink(f *testing.F) {
	for _, title := range []string{"a", "Città", "rss", "rss " + strings.Repeat("b", 80), "🎈", "A//B%"} {
		f.Add(title)
	}
	f.Fuzz(func(t *testing.T, title string) {
		if len(title) > 560 {
			t.Skip()
		}
		it := item{ID: 1, Root: 1, content: content{Title: title}}
		id, err := parseStoryPath(it.Permalink())
		if err != nil || id != it.ID || isRSS(it.Permalink()) {
			t.Errorf("invalid story URL %q", it.Permalink())
		}
	})
}

func TestShareLinks(t *testing.T) {
	s := testStore(t)
	founder(t, s, "writer")
	now := time.Now().Unix()
	story := &item{content: content{Title: "News", URL: "https://example.org/article"}}
	_, err := s.insert(story, "writer", "", "", now)
	must(t, err)
	comment := &item{Root: story.ID, Parent: story.ID, content: content{Text: "Hello"}}
	_, err = s.insert(comment, "writer", "", "", now)
	must(t, err)
	a, err := newApp(s, "https://example.test")
	must(t, err)

	for _, path := range []string{"/", "/new", "/comments", "/u/writer"} {
		html := getPage(t, a, path, 200, nil).Body.String()
		if !strings.Contains(html, `class="bookmark`) || strings.Contains(html, "data-share=") || strings.Contains(html, "share-menu") {
			t.Errorf("%s: expected bookmarks without sharing controls", path)
		}
		if (path == "/" || path == "/new") && !strings.Contains(html, `class="discussion" href="/item/1/news"`) {
			t.Errorf("%s: missing discussion link in story list", path)
		}
	}

	// A headline can point off-site. Sharing always opens the discussion.
	for path, links := range map[string][]string{
		"/item/1/news":          {"/item/1/news", "#c2"},
		"/item/1/news?show=new": {"/item/1/news", "/item/1/news#c2"},
	} {
		html := getPage(t, a, path, 200, nil).Body.String()
		if strings.Contains(html, `class="discussion"`) || !strings.Contains(html, "<h2>1 comment</h2>") {
			t.Errorf("%s: expected the comment count only in the thread heading", path)
		}
		if strings.Count(html, `id="share-menu"`) != 1 || strings.Count(html, `data-share="`) != len(links) {
			t.Errorf("%s: expected one menu and %d share buttons", path, len(links))
		}
		for _, link := range links {
			if !strings.Contains(html, `data-share="`+link+`"`) {
				t.Errorf("%s: missing share link %s", path, link)
			}
		}
	}
}

func TestStoryPermalinks(t *testing.T) {
	s := testStore(t)
	founder(t, s, "writer")
	q := authorRequest(t, s, "writer", time.Now().Unix())
	a := q.app
	must(t, q.submit(url.Values{"byline": {"named"}, "title": {"È una storia?"}, "text": {"Hello"}}, false))
	const first = "/item/1/e_una_storia"
	if q.w.Header().Get("Location") != first {
		t.Fatal("submission did not open the readable URL")
	}
	check := func(from, to string) {
		t.Helper()
		w := getPage(t, a, from, 302, nil)
		if got := w.Header().Get("Location"); got != to || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("redirect from %s to %q, want %s without caching", from, got, to)
		}
	}
	check("/item/1", first)
	check("/item/1/unrelated?show=new&since=10&other=1", first+"?show=new&since=10")
	check("/item/1?page=8", first+"?page=8")
	w := httptest.NewRecorder()
	a.ServeHTTP(w, httptest.NewRequest(http.MethodHead, a.origin+"/item/1/old", nil))
	if w.Code != 302 || w.Header().Get("Location") != first {
		t.Fatal("HEAD must follow the same route as GET")
	}
	html := getPage(t, a, first, 200, nil).Body.String()
	for _, link := range []string{`rel="canonical" href="` + a.origin + first + `"`, `href="/item/1/rss"`, `href="` + a.origin + `/item/1/rss"`} {
		if !strings.Contains(html, link) {
			t.Error("missing", link)
		}
	}
	for i := range 10 {
		check("/item/1/other_"+num(int64(i)), first)
	}
	if len(a.cache.pages) != 1 {
		t.Error("aliases populated the guest cache")
	}
	for _, bad := range []string{"01", "0", "1/", "1//foo", "1/UP", "1/_", "1/a__b", "1/ab_", "1/..", "1/a.b", "1/ab%2fcd", "%31", "1/%72ss", "1/%65_una_storia", "1/e_una_storia/rss", "1/" + strings.Repeat("a", 81)} {
		getPage(t, a, "/item/"+bad, 404, nil)
	}
	for _, input := range []string{"1", "/item/1", first, a.origin + first + "#c2", a.origin + first + "?focus=2#c2"} {
		if id, err := a.storyID(input); err != nil || id != 1 {
			t.Error("merge rejected", input)
		}
	}
	for _, input := range []string{"/item/1/rss", "/item/1/a/b", "/item/1/%61", "https://elsewhere.test" + first, "//elsewhere.test" + first} {
		if _, err := a.storyID(input); err == nil {
			t.Error("merge accepted", input)
		}
	}

	// Prime the old path and both feeds, then edit the title.
	guid := readRSS(t, a, "/rss", 1)[0].GUID
	readRSS(t, a, "/item/1/rss", 0)
	q.w = httptest.NewRecorder()
	must(t, q.post("/edit", url.Values{"id": {"1"}, "version": {"0"}, "title": {"Una modifica"}}))
	const second = "/item/1/una_modifica"
	if q.w.Header().Get("Location") != second {
		t.Fatal("edit redirected to stale title")
	}
	check(first, second)
	getPage(t, a, second, 200, nil)
	if after := readRSS(t, a, "/rss", 1)[0]; after.GUID != guid || after.Title != "Una modifica" || guid.Value != a.origin+"/item/1" {
		t.Fatal("edit changed the RSS identity or left a stale title")
	}
	must(t, q.post("/edit", url.Values{"id": {"1"}, "version": {"1"}, "title": {"RSS"}}))
	check(second, "/item/1")
	getPage(t, a, "/item/1", 200, nil)
	readRSS(t, a, "/item/1/rss", 0)
	must(t, q.post("/delete", url.Values{"id": {"1"}, "version": {"2"}, "confirm": {"yes"}}))
	for _, path := range []string{"/item/1", first, second} {
		getPage(t, a, path, 404, nil)
	}
}
