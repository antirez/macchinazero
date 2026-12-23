package main

import (
	"bytes"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func previewResponse(status int, content string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"text/html"}}, Body: io.NopCloser(strings.NewReader(content))}
}

func TestSharedPreviewRevalidation(t *testing.T) {
	q := previewWriter(t)
	start := q.Now
	const raw = "https://example.org/article"
	const modified = "Wed, 21 Oct 2015 07:28:00 GMT"
	ico, err := files.ReadFile("web/favicon.ico")
	must(t, err)
	var pages, icons int
	q.linkHTTP = previewTransport(func(r *http.Request) *http.Response {
		res := previewResponse(200, `<title>First</title><link rel="icon" href="/icon.ico">`)
		if r.URL.Path == "/icon.ico" {
			icons++
			if icons == 2 {
				if r.Header.Get("If-None-Match") != `"icon"` {
					t.Error("missing favicon validator")
				}
				return previewResponse(304, "")
			}
			res.Header.Set("ETag", `"icon"`)
			res.Body = io.NopCloser(bytes.NewReader(ico))
			return res
		}
		pages++
		if r.URL.Path == "/article" && pages > 2 {
			if r.Header.Get("If-None-Match") != `"v1"` || r.Header.Get("If-Modified-Since") != modified {
				t.Error("missing page validators")
			}
			if pages == 3 {
				return previewResponse(304, "")
			}
			return previewResponse(200, `<title>Second</title><link rel="icon" href="/icon.ico">`)
		}
		res.Header.Set("ETag", `"v1"`)
		res.Header.Set("Last-Modified", modified)
		return res
	})
	first := postPreview(t, q, raw)
	before := first.smart[raw]
	if before.Title != "First" || before.Icon == "" {
		t.Fatal("expected a full preview")
	}
	second := postPreview(t, q, raw+"#part")
	if second.smart[raw] != before || pages != 1 || icons != 1 {
		t.Fatal("did not share page and icon across posts")
	}
	postPreview(t, q, "https://example.org/other")
	if pages != 2 || icons != 1 {
		t.Fatal("did not reuse the declared favicon across distinct pages")
	}
	stored, err := redis.String(q.do("HGET", q.prefix+"i:1", "smart_links"))
	must(t, err)
	if strings.Contains(stored, "First") || strings.Contains(stored, before.Icon) {
		t.Fatal("duplicated external metadata on the item")
	}
	q.Now = start + titleFresh - 1
	postPreview(t, q, raw)
	if pages != 2 {
		t.Fatal("refreshed too early")
	}
	q.Now++
	if got := postPreview(t, q, raw); got.smart[raw] != before || pages != 3 || icons != 1 {
		t.Fatal("a 304 lost metadata or unnecessarily refreshed the icon")
	}
	q.Now++
	postPreview(t, q, raw)
	if pages != 3 {
		t.Fatal("304 did not renew freshness")
	}
	q.Now = start + iconFresh
	postPreview(t, q, raw)
	if got := previewItem(t, q, first.ID).smart[raw]; got.Title != "Second" || got.Icon != before.Icon || pages != 4 || icons != 2 {
		t.Fatalf("shared previews did not update, pages %d icons %d", pages, icons)
	}
}

func TestPreviewFailures(t *testing.T) {
	q := previewWriter(t)
	const raw = "https://example.org/news"
	var status, calls int
	q.linkHTTP = previewTransport(func(r *http.Request) *http.Response {
		if r.URL.Path == "/favicon.ico" {
			return previewResponse(404, "")
		}
		calls++
		return previewResponse(status, "<title>Title</title>")
	})
	check := func(code int, advance int64, want string, total int) {
		t.Helper()
		status = code
		q.Now += advance
		got := postPreview(t, q, raw).smart[raw]
		if got.Title != want || calls != total {
			t.Fatalf("status %d after %ds, got %q with %d calls, want %q with %d", code, advance, got.Title, calls, want, total)
		}
	}
	check(503, 0, "", 1)
	check(200, 3599, "", 1)
	check(200, 1, "Title", 2)
	check(502, titleFresh, "Title", 3)
	check(404, 3600, "Title", 4)
	check(404, 7200, "Title", 5)
	check(503, 14400, "Title", 6)
	check(200, 28800, "Title", 7)
	check(404, titleFresh, "Title", 8)
	check(410, 3600, "Title", 9)
	check(410, 7199, "Title", 9)
	check(404, 1, "", 10)
	if html := string(previewItem(t, q, 3).BodyHTML()); !strings.Contains(html, ">"+raw+"</a>") || strings.Contains(html, "smart-link") {
		t.Fatal("retired preview did not restore the clickable URL")
	}
	check(200, 14400, "Title", 11)
}

func TestSharedPreviewRemoval(t *testing.T) {
	q := previewWriter(t)
	const raw = "https://example.org/a"
	q.linkHTTP = previewTransport(func(r *http.Request) *http.Response {
		if r.URL.Path == "/favicon.ico" {
			return previewResponse(404, "")
		}
		return previewResponse(200, "<title>Test</title>")
	})
	first := postPreview(t, q, raw)
	second := postPreview(t, q, raw)
	other := postPreview(t, q, "https://example.org/b")
	key := first.smart[raw].Ref
	usage := func(ref string, want int) {
		t.Helper()
		count, err := redis.Int(q.do("HGET", q.prefix+"preview-refs", ref))
		if err != nil && err != redis.ErrNil {
			t.Fatal(err)
		}
		exists, err := redis.Bool(q.do("EXISTS", q.prefix+"preview:"+ref))
		must(t, err)
		if count != want || exists != (want > 0) {
			t.Fatalf("references %d, exists %v, want %d", count, exists, want)
		}
	}
	u, _ := url.Parse("https://example.org/favicon.ico")
	icon := previewKey(u, true)
	usage(key, 2)
	usage(icon, 2)
	must(t, q.post("/edit", url.Values{"id": {num(first.ID)}, "version": {"0"}, "title": {"Edited"}, "text": {"no links"}}))
	usage(key, 1)
	usage(icon, 2)
	for _, it := range []*item{second, other} {
		must(t, q.post("/delete", url.Values{"id": {num(it.ID)}, "version": {"0"}, "confirm": {"yes"}}))
		usage(key, 0)
	}
	usage(icon, 0)
}

func TestPreviewRedirectValidators(t *testing.T) {
	origin, _ := url.Parse("https://example.org/")
	prior := previewRecord{Value: "Old", Endpoint: digest(origin.String()), ETag: `"old"`}
	calls := 0
	transport := previewTransport(func(r *http.Request) *http.Response {
		calls++
		if calls == 1 {
			if r.Header.Get("If-None-Match") == "" {
				t.Fatal("missing validator")
			}
			res := previewResponse(302, "")
			res.Header.Set("Location", "https://different.example/new")
			return res
		}
		if r.Header.Get("If-None-Match") != "" {
			t.Fatal("leaked validator to redirected host")
		}
		res := previewResponse(302, "")
		res.Header.Set("Location", "https://apple.example.test/")
		return res
	})
	res := fetchLink(t.Context(), transport, "example.test", origin, false, prior)
	if calls != 2 || res.page != nil {
		t.Fatal("followed a redirect to this site")
	}
}

func TestPreviewServeWhileRefreshing(t *testing.T) {
	q := previewWriter(t)
	const raw = "https://news.example/updates"
	q.linkHTTP = previewTransport(func(r *http.Request) *http.Response {
		if r.URL.Path == "/favicon.ico" {
			return previewResponse(404, "")
		}
		return previewResponse(200, "<title>Before</title>")
	})
	first := postPreview(t, q, raw)
	q.Now += titleFresh
	started, release := make(chan string, 1), make(chan struct{})
	q.linkHTTP = blockedPages(started, release)
	must(t, q.post("/submit", url.Values{"title": {"Again"}, "text": {raw}, "byline": {"named"}}))
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("missing background revalidation")
	}
	read := func(path string) string { return getPage(t, q.app, path, 200, nil).Body.String() }
	old, shared := read(first.Permalink()), read("/item/2/again")
	close(release)
	q.linkPool.jobs.Wait()
	for _, html := range []string{old, shared} {
		if !strings.Contains(html, "<bdi>Before</bdi>") {
			t.Fatal("previous preview was missing while the refresh ran")
		}
	}
	for _, path := range []string{first.Permalink(), "/item/2/again"} {
		if !strings.Contains(read(path), "<bdi>/updates</bdi>") {
			t.Fatal("cached guest page did not pick up the refreshed title")
		}
	}
}
