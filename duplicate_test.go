package main

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gomodule/redigo/redis"
)

func TestSeparateStory(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	const link = "https://example.test/feature"
	hash, err := linkKey(link)
	must(t, err)
	original := &item{Sub: "music", content: content{Title: "Original", URL: link}}
	_, err = s.insert(original, "david", hash, "", now)
	must(t, err)
	q := authorRequest(t, s, "elena", now+1)
	q.CSRF = token()
	send := func(f url.Values) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		q.w = w
		q.r = httptest.NewRequest("POST", "/submit?sub=music", nil)
		must(t, q.post("/submit", f))
		return w
	}
	form := url.Values{"title": {"Another angle"}, "url": {link}, "text": {"Private text"}, "byline": {"named"}}
	review := func(w *httptest.ResponseRecorder) *duplicateStory {
		t.Helper()
		if w.Code != 303 || w.Header().Get("Location") != original.Permalink() {
			t.Fatalf("expected original, got %d %q", w.Code, w.Header().Get("Location"))
		}
		cookies := w.Result().Cookies()
		if len(cookies) != 1 {
			t.Fatal("missing temporary receipt")
		}
		fresh, err := s.get(original.ID, "elena")
		must(t, err)
		p := &page{request: q, Story: fresh}
		must(t, p.readDuplicate(cookies[0].Value))
		if p.Duplicate == nil || p.Duplicate.Confirmation == "" {
			t.Fatal("expected a separate story option")
		}
		return p.Duplicate
	}
	d := review(send(form))
	form.Set("separate", d.Confirmation)
	form.Set("reviewed", d.Reviewed)
	if w := send(form); w.Code != 400 {
		t.Fatal("missing checkbox accepted")
	}
	form.Set("confirm", "separate")
	form.Set("byline", "anonymous")
	if w := send(form); w.Code != 400 {
		t.Fatal("changed byline accepted")
	}
	form.Set("byline", "named")
	form.Set("url", link+"-other")
	if w := send(form); w.Code != 400 {
		t.Fatal("changed link accepted")
	}
	form.Set("url", link)
	_, err = s.run(moderate, "edit", now+1, "david", original.ID, "original", 0, "Updated", "updated")
	must(t, err)
	original, err = s.get(original.ID, "")
	must(t, err)
	// Editing the original requires a fresh review before charging.
	d = review(send(form))
	if d.Reviewed == form.Get("reviewed") {
		t.Fatal("stale revision")
	}
	balance(t, s, "elena", 42)
	form.Set("reviewed", d.Reviewed)
	form.Set("separate", d.Confirmation)
	form.Set("text", "Updated text")
	w := send(form)
	if w.Code != 303 || w.Header().Get("Location") == original.Permalink() {
		t.Fatal("expected a new story", w.Code)
	}
	id, err := parseStoryPath(w.Header().Get("Location"))
	must(t, err)
	created, err := s.get(id, "")
	must(t, err)
	if created.Sub != "music" || created.Text != "Updated text" || created.Author != "elena" || created.URL != link {
		t.Fatal("incorrect separate story")
	}
	balance(t, s, "elena", 38)
	// Double click and plain duplicate should both open the replacement for free.
	for range 2 {
		w = send(form)
		if w.Code != 303 || w.Header().Get("Location") != created.Permalink() {
			t.Fatal("did not return to the new story")
		}
		balance(t, s, "elena", 38)
		form.Del("separate")
		form.Del("reviewed")
		form.Del("confirm")
	}
}

func TestDuplicateDraftScope(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	q := authorRequest(t, s, "elena", now+1)
	q.CSRF = token()
	const link = "https://example.org/stories"
	hash, err := linkKey(link)
	must(t, err)
	original := &item{content: content{Title: "Original", URL: link}}
	_, err = s.insert(original, "david", hash, "", now)
	must(t, err)
	text := strings.Repeat("è", 4500) + "</textarea><b>secret</b>"
	q.r = httptest.NewRequest("POST", "/submit", nil)
	must(t, q.post("/submit", url.Values{"url": {link}, "byline": {"anonymous"}, "title": {"Other"}, "text": {text}}))
	w := q.w.(*httptest.ResponseRecorder)
	receipt := w.Result().Cookies()[0].Value
	key := q.duplicateKey(original.ID, receipt)
	ttl, err := redis.Int(s.do("TTL", key))
	must(t, err)
	if ttl <= 0 || ttl > 60 {
		t.Fatal("draft TTL", ttl)
	}
	check := func(csrf string, id int64) *duplicateStory {
		t.Helper()
		req := *q
		req.CSRF = csrf
		p := &page{request: &req, Story: &item{ID: id, Status: "live"}}
		must(t, p.readDuplicate(receipt))
		return p.Duplicate
	}
	if check(token(), original.ID) != nil || check(q.CSRF, original.ID+1) != nil {
		t.Fatal("draft crossed sessions or stories")
	}
	d := check(q.CSRF, original.ID)
	if d == nil || !d.Anonymous || d.Text != text || !d.TooLong() {
		t.Fatal("lost draft text or byline")
	}
	if check(q.CSRF, original.ID) != nil {
		t.Fatal("replayed receipt")
	}
	balance(t, s, "elena", 42)
}
