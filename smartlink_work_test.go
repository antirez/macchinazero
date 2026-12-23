package main

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func TestPreviewBackfill(t *testing.T) {
	q := previewWriter(t)
	started, release := make(chan string, 20), make(chan struct{})
	close(release)
	q.linkHTTP = blockedPages(started, release)
	put := func(text string) int64 {
		t.Helper()
		it := &item{content: content{Title: "From https://skip.example/title", Text: text}}
		_, err := q.insert(it, "writer", "", "", q.Now)
		must(t, err)
		return it.ID
	}
	oldest := put("https://news.example/last")
	for range 33 {
		put("plain text")
	}
	put("https://example.test/about https://news.example/shared#part")
	put("https://news.example/shared")
	put("https://news.example/verify/one-time https://news.example/path?api_key=secret [label](https://news.example/custom) " + fence + "https://news.example/sample" + fence)
	hidden := put("https://news.example/removed")
	_, err := q.run(moderate, "remove", q.Now, "writer", hidden, "")
	must(t, err)
	latest := put(strings.Repeat("X", 1100) + " https://news.example/first")
	_, err = q.run(previewWork, "start")
	must(t, err)
	put("https://news.example/after-start")
	step := func(a *app, b *previewBatch) *previewBatch {
		t.Helper()
		next, err := a.previewStep(t.Context(), b, q.Now)
		must(t, err)
		return next
	}
	q.linkPool.requests <- struct{}{}
	if step(q.app, nil) != nil || len(started) != 0 {
		t.Fatal("backfill competed with a foreground job")
	}
	<-q.linkPool.requests
	b := step(q.app, nil)
	if b == nil || len(started) != 1 || <-started != "/first" {
		t.Fatalf("newest visible page was not first: %+v", b)
	}
	if it := previewItem(t, q, latest); it.smart["https://news.example/first"].Title != "/first" {
		t.Fatal("missed a URL outside the article opening")
	}
	// A replacement process picks up the unacknowledged batch, skips the
	// fresh URL and observes the same Redis throttle as the original.
	worker, err := newApp(q.store, q.origin)
	must(t, err)
	worker.linkHTTP = q.linkHTTP
	_, err = worker.run(previewWork, "start")
	must(t, err)
	b = step(worker, nil)
	if b == nil || len(started) != 0 {
		t.Fatal("second process bypassed the two-second pace")
	}
	for i := 0; i < 8; i++ {
		_, err = q.do("DEL", q.prefix+"preview-pace")
		must(t, err)
		b = step(worker, b)
	}
	if len(started) != 2 || <-started != "/shared" || <-started != "/last" {
		t.Fatal("backfill repeated, skipped, or fetched an excluded link")
	}
	cursor, err := redis.Int64(q.do("GET", q.prefix+"upgrade:previews"))
	must(t, err)
	if cursor != 0 || len(previewItem(t, q, oldest).smart) != 1 {
		t.Fatal("migration did not finish")
	}
	if html := string(previewItem(t, q, 35).BodyHTML()); !strings.Contains(html, "<bdi>About</bdi>") || !strings.Contains(html, "<bdi>/shared</bdi>") {
		t.Fatal("missing local or shared historical link")
	}
}

func TestPreviewDiscussionActivity(t *testing.T) {
	q := previewWriter(t)
	_, err := q.run(previewWork, "start")
	must(t, err)
	const raw = "https://example.org/news"
	var calls int
	q.linkHTTP = previewTransport(func(r *http.Request) *http.Response {
		if r.URL.Path == "/favicon.ico" {
			return previewResponse(404, "")
		}
		calls++
		return previewResponse(200, "<title>revision "+num(int64(calls))+"</title>")
	})
	it := postPreview(t, q, raw)
	q.Now += titleFresh
	page := func() string { return getPage(t, q.app, it.Permalink(), 200, nil).Body.String() }
	if !strings.Contains(page(), "<bdi>revision 1</bdi>") || calls != 1 {
		t.Fatal("reading a stale preview should use cached data")
	}
	_, err = q.previewStep(t.Context(), nil, q.Now)
	must(t, err)
	if calls != 1 {
		t.Fatal("refreshed an inactive discussion")
	}
	must(t, q.post("/comment", url.Values{"root": {"1"}, "parent": {"1"}, "text": {"new activity"}, "comment_policy": {"1"}, "byline": {"named"}}))
	if calls != 1 || !strings.Contains(page(), "<bdi>revision 1</bdi>") {
		t.Fatal("posting waited for revalidation")
	}
	_, err = q.previewStep(t.Context(), nil, q.Now)
	must(t, err)
	if calls != 2 || !strings.Contains(page(), "<bdi>revision 2</bdi>") {
		t.Fatal("did not update the cached discussion")
	}
}

func TestPreviewWorkSkipsRemovedURL(t *testing.T) {
	q := previewWriter(t)
	const raw = "https://example.org/discard"
	it := &item{content: content{Title: "Before", Text: raw}}
	_, err := q.insert(it, "writer", "", "", q.Now)
	must(t, err)
	_, err = q.run(previewWork, "start")
	must(t, err)
	b, err := q.previewBatch(time.Now().Unix())
	must(t, err)
	if b == nil || len(b.jobs) != 1 {
		t.Fatal("missing pending link")
	}
	must(t, q.post("/edit", url.Values{"id": {"1"}, "title": {"After"}, "version": {"0"}, "text": {"removed"}}))
	q.linkHTTP = previewTransport(func(r *http.Request) *http.Response {
		t.Error("contacted removed link")
		return previewResponse(404, "")
	})
	_, err = q.previewStep(t.Context(), b, q.Now)
	must(t, err)
}

func TestPreviewBackfillSharedURLAfterEdit(t *testing.T) {
	q := previewWriter(t)
	const raw = "https://news.example/shared"
	for range 2 {
		it := &item{content: content{Title: "Before", Text: raw}}
		_, err := q.insert(it, "writer", "", "", q.Now)
		must(t, err)
	}
	_, err := q.run(previewWork, "start")
	must(t, err)
	b, err := q.previewBatch(q.Now)
	must(t, err)
	// The newest post supplied the job for both posts. It loses its link
	// while the worker is waiting for a fetch slot.
	must(t, q.post("/edit", url.Values{"id": {"2"}, "title": {"After"}, "version": {"0"}, "text": {"removed"}}))
	var calls int
	q.linkHTTP = previewTransport(func(r *http.Request) *http.Response {
		if r.URL.Path == "/favicon.ico" {
			return previewResponse(404, "")
		}
		calls++
		return previewResponse(200, "<title>Shared</title>")
	})
	for range 3 {
		b, err = q.previewStep(t.Context(), b, q.Now)
		must(t, err)
	}
	if calls != 1 || previewItem(t, q, 1).smart[raw].Title != "Shared" || len(previewItem(t, q, 2).smart) != 0 {
		t.Fatalf("missed the surviving reference or restored the removed one, page requests: %d", calls)
	}
}

func TestPreviewLostLease(t *testing.T) {
	q := previewWriter(t)
	const raw = "https://example.org/shared"
	it := &item{content: content{Title: "Before", Text: raw}}
	_, err := q.insert(it, "writer", "", "", q.Now)
	must(t, err)
	_, err = q.run(previewWork, "start")
	must(t, err)
	b, err := q.previewBatch(q.Now)
	must(t, err)
	ref := b.jobs[0].ref
	// Another instance took the lease but never saved a response.
	claim, err := q.run(previewCache, "claim", ref, "interrupted", it.ID, raw, q.Now, ref, false)
	must(t, err)
	if !strings.HasPrefix(claim, "fetch") {
		t.Fatal("missing initial lease")
	}
	var calls int
	q.linkHTTP = previewTransport(func(r *http.Request) *http.Response {
		if r.URL.Path == "/favicon.ico" {
			return previewResponse(404, "")
		}
		calls++
		return previewResponse(200, "<title>Shared</title>")
	})
	b, err = q.previewStep(t.Context(), b, q.Now)
	must(t, err)
	if b == nil || len(b.jobs) != 1 || calls != 0 {
		t.Fatal("advanced past an unfinished lookup")
	}
	_, err = q.do("DEL", q.prefix+"preview-lock:"+ref)
	must(t, err)
	b, err = q.previewStep(t.Context(), b, q.Now+11)
	must(t, err)
	if b != nil || calls != 1 {
		t.Fatal("did not resume after lease expiry")
	}
	result, err := q.run(previewCache, "finish", ref, "interrupted", `{"value":"Stale"}`)
	must(t, err)
	if result != "skip" || previewItem(t, q, it.ID).smart[raw].Title != "Shared" {
		t.Fatal("late result overwrote current title")
	}
}

func TestPreviewActivityBatches(t *testing.T) {
	q := previewWriter(t)
	_, err := q.run(previewWork, "start")
	must(t, err)
	q.linkHTTP = previewTransport(func(r *http.Request) *http.Response {
		if r.URL.Path == "/favicon.ico" {
			return previewResponse(404, "")
		}
		return previewResponse(200, "<title>Initial</title>")
	})
	postPreview(t, q, "https://news.example/root")
	comment := func(text string) {
		t.Helper()
		must(t, q.post("/comment", url.Values{"root": {"1"}, "parent": {"1"}, "text": {text}, "byline": {"named"}, "comment_policy": {"1"}}))
		q.linkPool.jobs.Wait()
	}
	comment("https://news.example/older")
	comment("https://news.example/hidden")
	for range 33 {
		comment("hello")
	}
	comment("https://news.example/newer")
	_, err = q.run(moderate, "remove", q.Now, "writer", 3, "")
	must(t, err)
	_, err = q.do("DEL", q.prefix+"preview-active", q.prefix+"preview-touch:1")
	must(t, err)
	q.Now += titleFresh
	comment("recent activity")
	var seen []string
	q.linkHTTP = previewTransport(func(r *http.Request) *http.Response {
		if r.URL.Path == "/favicon.ico" {
			return previewResponse(404, "")
		}
		seen = append(seen, r.URL.Path)
		return previewResponse(200, "<title>Refreshed</title>")
	})
	var b *previewBatch
	for range 6 {
		_, err = q.do("DEL", q.prefix+"preview-pace")
		must(t, err)
		b, err = q.previewStep(t.Context(), b, q.Now)
		must(t, err)
	}
	if strings.Join(seen, ",") != "/newer,/root,/older" {
		t.Fatalf("unexpected refreshes across discussion batches: %v", seen)
	}
}
