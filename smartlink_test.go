package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gomodule/redigo/redis"
)

func TestSmartLinkHead(t *testing.T) {
	for _, tc := range []struct{ html, title, icon string }{
		{`<title>Tab</title><meta name="twitter:title" content="Social"><meta content=" News &amp;    views " property="og:title"><link rel="shortcut icon" href="/news.ico">`, "News & views", "/news.ico"},
		{`<title>Tab</title><META NAME="twitter:title" content="Social"><link rel="apple-touch-icon" href="icon.png"><link rel="icon" href="/favicon.ico">`, "Social", "icon.png"},
		{`<title>The &lt;site&gt;</title><script>document.title="Wrong"</script><body><meta property="og:title" content="Ignore">`, "The <site>", ""},
		{`<meta property="og:title" content=""><body><title>Ignored</title>`, "", ""},
		{"<title>" + strings.Repeat("ø", 130) + "</title>", strings.Repeat("ø", 119) + "…", ""},
	} {
		title, icon := linkHead([]byte(tc.html))
		if title != tc.title || icon != tc.icon {
			t.Errorf("got %q %q, want %q %q", title, icon, tc.title, tc.icon)
		}
	}
}

func TestSmartLinkDestinations(t *testing.T) {
	for _, raw := range []string{"127.0.0.1", "0.1.2.3", "10.1.2.3", "100.64.0.1", "172.16.0.1", "192.168.10.1", "203.0.113.1", "169.254.169.254", "::1", "fc00::1", "fe80::1", "::ffff:192.168.1.1", "64:ff9b::a00:1", "2001:db8::1", "2002::1"} {
		if publicLinkIP(netip.MustParseAddr(raw)) {
			t.Errorf("accepted non-public %s", raw)
		}
	}
	for _, raw := range []string{"1.1.1.1", "2606:4700:4700::1111"} {
		if !publicLinkIP(netip.MustParseAddr(raw)) {
			t.Errorf("rejected %s", raw)
		}
	}
	for _, raw := range []string{"file:///hello", "https://user@example.com/", "http://localhost/", "https://site.test/", "https://example.com:8080/", "https://host.local", "http://10.0.0.1", "https://[::1]/", "https://example.org/invite/abc", "https://example.org/%76erify", "https://example.org/?access_token=secret", "https://example.org/?Sig=secret", "https://example.org/?%63ode=secret"} {
		u, err := url.Parse(raw)
		must(t, err)
		if previewURL(u, "site.test") {
			t.Errorf("accepted %s", raw)
		}
	}
	for _, data := range [][]byte{[]byte("<svg/>"), {0, 0, 1, 0, 1, 0}, make([]byte, 40)} {
		if linkIcon(data) != "" {
			t.Error("accepted a non-raster icon")
		}
	}
	var huge bytes.Buffer
	must(t, png.Encode(&huge, image.NewRGBA(image.Rect(0, 0, 513, 10))))
	if linkIcon(huge.Bytes()) != "" {
		t.Fatal("oversized image accepted")
	}
}

type previewTransport func(*http.Request) *http.Response

func (rt previewTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	res := rt(r)
	res.Request = r
	return res, nil
}

func previewWriter(t *testing.T) *request {
	t.Helper()
	s := testStore(t)
	founder(t, s, "writer")
	q := authorRequest(t, s, "writer", time.Now().Unix())
	t.Cleanup(q.linkPool.jobs.Wait)
	return q
}

func postPreview(t *testing.T, q *request, text string) *item {
	t.Helper()
	must(t, q.post("/submit", url.Values{"title": {"Links"}, "text": {text}, "byline": {"named"}}))
	q.linkPool.jobs.Wait()
	id, err := redis.Int64(q.do("GET", q.prefix+"seq"))
	must(t, err)
	return previewItem(t, q, id)
}

func previewItem(t *testing.T, q *request, id int64) *item {
	t.Helper()
	it, err := q.get(id, "")
	must(t, err)
	q.preparePreviews(nil, true, it)
	return it
}

func TestSmartLinkLookup(t *testing.T) {
	q := previewWriter(t)
	calls := 0
	data, err := files.ReadFile("web/favicon.ico")
	must(t, err)
	q.linkHTTP = previewTransport(func(r *http.Request) *http.Response {
		calls++
		if r.Method != "GET" || r.Header.Get("Cookie")+r.Header.Get("Referer")+r.Header.Get("Authorization")+r.URL.Fragment != "" {
			t.Error("lookups must be anonymous and omit fragments")
		}
		header := make(http.Header)
		header.Set("Content-Type", "text/html; charset=utf-8")
		body := ""
		status := 200
		switch r.URL.String() {
		case "https://news.example.org/start":
			status = 302
			header.Set("Location", "/articles/news")
		case "https://news.example.org/articles/news":
			body = `<meta content="News &amp; words" property="og:title"><link rel="icon" href="news.ico">`
		case "https://news.example.org/articles/news.ico":
			header.Set("Content-Type", "image/x-icon")
			body = string(data)
		case "https://news.example.org/blocked":
			status = 302
			header.Set("Location", "http://localhost/")
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
		return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader(body))}
	})
	lookup := func(path string) smartLink {
		raw := "https://news.example.org/" + path
		return postPreview(t, q, raw).smart[raw]
	}
	if lookup("blocked").Title != "" || calls != 1 {
		t.Fatal("followed unsafe redirect")
	}
	link := lookup("start")
	if link.Title != "News & words" || calls != 4 {
		t.Fatal("missing preview")
	}
	data, err = base64.StdEncoding.DecodeString(link.Icon)
	must(t, err)
	icon, err := png.Decode(bytes.NewReader(data))
	must(t, err)
	if icon.Bounds() != image.Rect(0, 0, 16, 16) {
		t.Fatal("wrong icon size")
	}
}

func TestSmartLinkPublication(t *testing.T) {
	s := testStore(t)
	founder(t, s, "writer")
	q := authorRequest(t, s, "writer", time.Now().Unix())
	started, release := make(chan string, 20), make(chan struct{})
	q.linkHTTP = blockedPages(started, release)
	t.Cleanup(q.linkPool.jobs.Wait)
	raw := "https://www.example.org/article?id=12&lang=it#top"
	text := "See " + raw + ".\n[My title](https://other.example/label)\n" + fence + "\nhttps://other.example/code\n" + fence
	form := url.Values{"title": {"See https://other.example/title"}, "url": {"https://other.example/url"}, "text": {text},
		"smart": {`[{"title":"Forged"}]`}}
	q.r.URL.Path = "/submit"
	q.r.Header.Set("X-Fragment", "story")
	q.r.Header.Set("X-Publication-Key", "this-form")
	if err := q.post("/submit", form); err == nil {
		t.Fatal("accepted missing byline")
	}
	q.linkPool.jobs.Wait()
	if len(started) != 0 {
		t.Fatal("contacted a destination before publication")
	}
	form.Set("byline", "named")
	ctx, cancel := context.WithCancel(t.Context())
	q.r = q.r.WithContext(ctx)
	must(t, q.post("/submit", form))
	cancel() // The handler has returned. Work belongs to the server.
	select {
	case path := <-started:
		if path != "/article" {
			t.Fatalf("unexpected request %q", path)
		}
	case <-time.After(time.Second):
		t.Fatal("lookup did not start")
	}
	check := func(id int64, want bool) {
		t.Helper()
		it := previewItem(t, q, id)
		html := string(it.BodyHTML())
		if want {
			if it.Text != text || strings.Count(html, `class="smart-link"`) != 1 ||
				!strings.Contains(html, `href="https://www.example.org/article?id=12&amp;lang=it#top"`) ||
				!strings.Contains(html, "<bdi>/article</bdi>") || !strings.Contains(html, ">example.org</span>") ||
				!strings.Contains(html, ">My title</a>") {
				t.Fatalf("unexpected preview %s", html)
			}
		} else if strings.Contains(html, "smart-link") {
			t.Fatal("unexpected preview")
		}
	}
	check(1, false)
	close(release)
	q.linkPool.jobs.Wait()
	check(1, true)
	must(t, q.post("/submit", form)) // Reuse the receipt.
	q.linkPool.jobs.Wait()
	if len(started) != 0 {
		t.Fatal("requested a title, story URL, code, label or duplicate")
	}
	q.r.Header = make(http.Header)
	q.r.URL.Path = "/comment"
	form.Set("root", "1")
	form.Set("parent", "1")
	form.Set("comment_policy", "1")
	must(t, q.post("/comment", form))
	q.linkPool.jobs.Wait()
	check(3, true)
	form.Set("parent", "3")
	must(t, q.post("/comment", form))
	q.linkPool.jobs.Wait()
	check(4, true)
	form.Set("id", "4")
	form.Set("version", "0")
	form.Set("confirm", "yes")
	must(t, q.post("/delete", form))
	check(4, false)
	form.Set("id", "1")
	form.Set("text", "[Edited]("+raw+")")
	must(t, q.post("/edit", form))
	q.linkPool.jobs.Wait()
	check(1, false)
	if len(started) != 0 {
		t.Fatalf("repeated the same URL lookup %d times", len(started))
	}
}

func TestSmartLinkEdits(t *testing.T) {
	s := testStore(t)
	founder(t, s, "writer")
	q := authorRequest(t, s, "writer", time.Now().Unix())
	started, release := make(chan string, 20), make(chan struct{})
	q.linkHTTP = blockedPages(started, release)
	t.Cleanup(q.linkPool.jobs.Wait)
	const legacy = "https://example.org/legacy"
	const keep = "https://example.org/keep"
	const remove = "https://example.org/remove"
	it := &item{content: content{Title: "Before previews", Text: legacy}}
	_, err := s.insert(it, "writer", "", "", q.Now)
	must(t, err)
	form := url.Values{"id": {"1"}, "version": {"0"}, "title": {it.Title}, "text": {legacy + " " + keep + " " + remove}}
	must(t, q.post("/edit", form))
	for range 2 {
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("lookups did not start")
		}
	}
	form.Set("text", "Edited: "+legacy+" "+keep+"#part")
	if err := q.post("/edit", form); err == nil {
		t.Fatal("stale edit accepted")
	}
	form.Set("version", "1")
	must(t, q.post("/edit", form))
	close(release)
	q.linkPool.jobs.Wait()
	got := previewItem(t, q, 1)
	if len(started) != 0 || len(got.smart) != 1 || got.smart[keep].Title != "/keep" || got.Version != 2 {
		t.Fatalf("unexpected late results %+v, version %d, lookups %d", got.smart, got.Version, len(started))
	}
	form.Set("version", "2")
	form.Set("text", legacy+" "+keep+" https://example.org/later")
	must(t, q.post("/edit", form))
	q.linkPool.jobs.Wait()
	got = previewItem(t, q, 1)
	if len(started) != 1 || len(got.smart) != 2 || got.smart[keep].Title != "/keep" || got.smart[legacy].Title != "" {
		t.Fatalf("retried existing links or dropped previews %+v", got.smart)
	}
}

func TestSmartLinkDeletedWhileFetching(t *testing.T) {
	s := testStore(t)
	founder(t, s, "writer")
	q := authorRequest(t, s, "writer", time.Now().Unix())
	started, release := make(chan string, 1), make(chan struct{})
	q.linkHTTP = blockedPages(started, release)
	must(t, q.post("/submit", url.Values{"title": {"Delete this"}, "text": {"https://example.org/delayed"}, "byline": {"named"}}))
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("lookup did not start")
	}
	must(t, q.post("/delete", url.Values{"id": {"1"}, "version": {"0"}, "confirm": {"yes"}}))
	close(release)
	q.linkPool.jobs.Wait()
	it, err := s.get(1, "")
	must(t, err)
	if len(started) != 0 || len(it.smart) != 0 {
		t.Fatal("late preview survived deletion")
	}
}

func TestSmartLinkFallback(t *testing.T) {
	q := previewWriter(t)
	q.linkHTTP = previewTransport(func(r *http.Request) *http.Response {
		data := "<title>Page title</title>"
		if r.URL.Path == "/favicon.ico" {
			data = "<svg/>"
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/html"}}, Body: io.NopCloser(strings.NewReader(data))}
	})
	const raw = "https://example.org/article"
	if got := postPreview(t, q, raw).smart[raw]; got.Title != "Page title" || got.Icon != "" {
		t.Fatal("missing text-only fallback")
	}
}

// Hold page responses until all callers are waiting. The icon is optional.
func blockedPages(started chan<- string, release <-chan struct{}) previewTransport {
	return func(r *http.Request) *http.Response {
		res := &http.Response{StatusCode: 404, Header: make(http.Header), Body: http.NoBody}
		if r.URL.Path == "/favicon.ico" || r.URL.Fragment != "" {
			return res
		}
		started <- r.URL.Path
		select {
		case <-r.Context().Done():
		case <-release:
			res.StatusCode = 200
			res.Header.Set("Content-Type", "text/html")
			res.Body = io.NopCloser(strings.NewReader("<title>" + r.URL.Path + "</title>"))
		}
		return res
	}
}

func TestSmartLinkBurst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pool := newPreviewPool(4, 12)
		started, release := make(chan string, 20), make(chan struct{})
		done := make(chan struct{}, 20)
		for range 16 {
			if !pool.enqueue(t.Context(), func(ctx context.Context) {
				started <- "work"
				<-release
				done <- struct{}{}
			}) {
				t.Fatal("rejected a job within capacity")
			}
		}
		synctest.Wait()
		if len(started) != 4 || len(pool.requests) != 16 || pool.enqueue(t.Context(), nil) {
			t.Fatal("expected four active, twelve queued and a plain link on overflow")
		}
		close(release)
		pool.jobs.Wait()
		if len(done) != 16 || len(pool.requests) != 0 || len(pool.fetches) != 0 {
			t.Fatal("lost work or leaked slots")
		}
	})
}

func TestSmartLinkSharingAndCancellation(t *testing.T) {
	q := previewWriter(t)
	other := authorRequest(t, q.store, "writer", q.Now)
	started, release := make(chan string, 8), make(chan struct{})
	q.linkHTTP = blockedPages(started, release)
	other.linkHTTP = q.linkHTTP
	const raw = "https://example.org/article"
	must(t, q.post("/submit", url.Values{"title": {"First"}, "text": {raw}, "byline": {"named"}}))
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("lookup did not start")
	}
	postPreview(t, other, raw+"#other")
	close(release)
	q.linkPool.jobs.Wait()
	if len(started) != 0 || previewItem(t, other, 2).smart[raw].Title != "/article" {
		t.Fatal("concurrent processes did not share the lookup")
	}
	synctest.Test(t, func(t *testing.T) {
		pool := newPreviewPool(1, 1)
		pool.enqueue(t.Context(), func(ctx context.Context) { <-ctx.Done() })
		synctest.Wait()
		ctx, cancel := context.WithCancel(t.Context())
		pool.enqueue(ctx, func(context.Context) { t.Error("expired lookup contacted the destination") })
		cancel()
		pool.jobs.Wait()
	})
}

func TestSmartLinkStalledHandshake(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transport := linkTransport.Clone()
		client, server := net.Pipe()
		defer server.Close()
		transport.DialContext = func(context.Context, string, string) (net.Conn, error) {
			return client, nil
		}
		// Read the TLS greeting but never answer. The transport must close
		// the socket even after the job has given up waiting for it.
		closed := make(chan struct{})
		go func() {
			io.Copy(io.Discard, server)
			close(closed)
		}()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		page, _ := url.Parse("https://news.example/slow")
		fetchLink(ctx, transport, "example.test", page, false, previewRecord{})
		select {
		case <-closed:
		case <-time.After(4 * time.Second):
			t.Fatal("connection survived the preview deadline")
		}
	})
}

func TestSmartLinkSlowIcon(t *testing.T) {
	q := previewWriter(t)
	q.linkHTTP = previewTransport(func(r *http.Request) *http.Response {
		if r.URL.Path == "/favicon.ico" {
			return &http.Response{StatusCode: 504, Body: http.NoBody}
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/html"}},
			Body: io.NopCloser(strings.NewReader("<title>News &amp; &lt;views&gt;</title>"))}
	})
	it := postPreview(t, q, "https://example.org")
	if !strings.Contains(string(it.BodyHTML()), "News &amp; &lt;views&gt;") {
		t.Fatal("lost or failed to escape the title when the favicon timed out")
	}
}

func TestSmartLinkLimits(t *testing.T) {
	s := testStore(t)
	founder(t, s, "writer")
	q := authorRequest(t, s, "writer", time.Now().Unix())
	started, release := make(chan string, 30), make(chan struct{})
	close(release)
	q.linkHTTP = blockedPages(started, release)
	for i, want := range []int{8, 4, 0} {
		var urls []string
		for j := range 10 {
			urls = append(urls, "https://example.org/"+num(int64(i*10+j)))
		}
		text := strings.Join(urls, " ")
		it := postPreview(t, q, text)
		if it.Text != text || strings.Count(string(it.BodyHTML()), `class="smart-link"`) != want || it.Version != 0 {
			t.Fatalf("post %d, want %d previews, got %s", i+1, want, it.BodyHTML())
		}
	}
	if len(started) != 12 {
		t.Fatalf("expected 12 lookups, got %d", len(started))
	}
	q.User = nil
	for range 28 {
		if !q.allowLink() {
			t.Fatal("source budget depleted too early")
		}
	}
	if q.allowLink() {
		t.Fatal("exceeded source budget")
	}
	q.Now += 60
	if !q.allowLink() {
		t.Fatal("source budget did not reset")
	}
}
