package main

import (
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestPublicSitemaps(t *testing.T) {
	s, now, key := moderatorFixture(t)
	q := authorRequest(t, s, "david", now)
	must(t, q.login("david", key))
	cookie := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	a := q.app
	_, err := s.run(communities, "propose", now, "david", "pending", 2)
	must(t, err)
	story := &item{content: content{Title: "Città & links", URL: "https://example.org/article"}}
	_, err = s.insert(story, "operator", "", "", now)
	must(t, err)
	local := &item{Sub: "music", content: content{Title: "Jazz"}}
	_, err = s.insert(local, "alice", "", "", now)
	must(t, err)
	_, err = s.insert(&item{Root: local.ID, Parent: local.ID, content: content{Text: "Reply"}}, "operator", "", "", now)
	must(t, err)

	robots := getPage(t, a, "/robots.txt", 200, nil)
	if !strings.Contains(robots.Body.String(), "Sitemap: "+a.origin+"/sitemap.xml\n") {
		t.Fatal("sitemap not advertised in robots.txt")
	}
	read := func(path string) []string {
		t.Helper()
		w := getPage(t, a, path, 200, cookie)
		if w.Header().Get("Set-Cookie") != "" || w.Header().Get("Content-Type") != "application/xml; charset=utf-8" ||
			!strings.HasPrefix(w.Body.String(), xml.Header) {
			t.Fatal("invalid public response", path)
		}
		var doc struct {
			XMLName xml.Name
			Maps    []string `xml:"sitemap>loc"`
			URLs    []string `xml:"url>loc"`
		}
		must(t, xml.Unmarshal(w.Body.Bytes(), &doc))
		tag, locs := "urlset", doc.URLs
		if path == "/sitemap.xml" {
			tag, locs = "sitemapindex", doc.Maps
		}
		if doc.XMLName.Space != "http://www.sitemaps.org/schemas/sitemap/0.9" || doc.XMLName.Local != tag {
			t.Fatal(doc.XMLName)
		}
		for i, loc := range locs {
			if !strings.HasPrefix(loc, a.origin+"/") {
				t.Fatal("not an absolute local URL", loc)
			}
			locs[i] = strings.TrimPrefix(loc, a.origin)
		}
		return locs
	}
	index := read("/sitemap.xml")
	hits := a.cache.listings.Hits
	read("/sitemap.xml")
	if a.cache.listings.Hits != hits+1 {
		t.Fatal("sitemap index was rebuilt on a repeated request")
	}
	slices.Sort(index)
	if !slices.Equal(index, []string{"/sitemap-1.xml", "/sitemap-home-1.xml", "/sitemap-music-1.xml"}) {
		t.Fatal(index)
	}
	for _, path := range index {
		for _, link := range read(path) {
			h := getPage(t, a, link, 200, nil).Body.String()
			if !strings.Contains(h, `rel="canonical" href="`+a.origin+link+`"`) || strings.Contains(h, `content="noindex"`) {
				t.Fatal("non-canonical sitemap entry", link)
			}
		}
	}
	home := read("/sitemap-1.xml")
	if !slices.Contains(home, "/") || !slices.Contains(home, story.Permalink()) ||
		!slices.Equal(read("/sitemap-music-1.xml"), []string{"/s/music", local.Permalink()}) ||
		!slices.Equal(read("/sitemap-home-1.xml"), []string{"/s/home"}) {
		t.Fatal("missing or misplaced site, community or story URL", home)
	}
	// A cached entry must not expose old titles after edits or removals.
	_, err = s.run(moderate, "edit", now, "alice", local.ID, "jazz", 0, "Blues", "blues")
	must(t, err)
	if got := read("/sitemap-music-1.xml"); !slices.Equal(got, []string{"/s/music", local.Link() + "/blues"}) {
		t.Fatal("stale title", got)
	}
	_, err = s.run(moderate, "remove", now, "operator", local.ID, "")
	must(t, err)
	if got := read("/sitemap-music-1.xml"); !slices.Equal(got, []string{"/s/music"}) {
		t.Fatal("removed story", got)
	}
	_, err = s.run(moderate, "delete", now, "operator", story.ID, "", 0)
	must(t, err)
	if got := read("/sitemap-1.xml"); slices.Contains(got, story.Permalink()) || slices.Contains(got, story.Link()) {
		t.Fatal("deleted discussion", got)
	}
	for _, path := range []string{"/sitemap-0.xml", "/sitemap-01.xml", "/sitemap-2.xml", "/sitemap-pending-1.xml", "/sitemap-unknown-1.xml", "/sitemap-%31.xml"} {
		getPage(t, a, path, 404, nil)
	}
	w := getPage(t, a, "/sitemap.xml", 200, nil)
	r := httptest.NewRequest(http.MethodGet, a.origin+"/sitemap.xml", nil)
	r.Header.Set("If-None-Match", w.Header().Get("ETag"))
	cached := httptest.NewRecorder()
	a.ServeHTTP(cached, r)
	if cached.Code != http.StatusNotModified || cached.Body.Len() != 0 {
		t.Fatal("sitemap revalidation failed", cached.Code)
	}
	for _, name := range []string{"alice", "bruno"} {
		_, err = s.run(communities, "back", now, name, "pending", 2)
		must(t, err)
	}
	if !slices.Contains(read("/sitemap.xml"), "/sitemap-pending-1.xml") {
		t.Fatal("new community missing from cached sitemap index")
	}
}

func TestSitemapPagination(t *testing.T) {
	s := testStore(t)
	founder(t, s, "writer")
	a, err := newApp(s, "https://example.test")
	must(t, err)
	var last *item
	for i := 0; i <= sitemapStories; i++ {
		if i == sitemapStories {
			getPage(t, a, "/sitemap.xml", 200, nil)
		}
		last = &item{content: content{Title: "Story"}}
		_, err = s.insert(last, "writer", "", "", a.started.Unix())
		must(t, err)
	}
	var index sitemapIndex
	must(t, xml.Unmarshal(getPage(t, a, "/sitemap.xml", 200, nil).Body.Bytes(), &index))
	if len(index.Maps) != 2 || index.Maps[1].Loc != a.origin+"/sitemap-2.xml" {
		t.Fatal(index)
	}
	first := getPage(t, a, "/sitemap-1.xml", 200, nil).Body.String()
	var second sitemapURLs
	must(t, xml.Unmarshal(getPage(t, a, "/sitemap-2.xml", 200, nil).Body.Bytes(), &second))
	if strings.Count(first, "/item/") != sitemapStories || strings.Contains(first, last.Permalink()) ||
		len(second.URLs) != 1 || second.URLs[0].Loc != a.origin+last.Permalink() {
		t.Fatal("sitemap page boundary")
	}
	_, err = s.run(moderate, "remove", a.started.Unix(), "writer", last.ID, "")
	must(t, err)
	if strings.Contains(getPage(t, a, "/sitemap.xml", 200, nil).Body.String(), "/sitemap-2.xml") {
		t.Fatal("empty page still in cached sitemap index")
	}
}
