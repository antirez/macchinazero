package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestStoryPreview(t *testing.T) {
	s := testStore(t)
	key := founder(t, s, "writer")
	now := time.Now().Unix()
	q := authorRequest(t, s, "writer", now)
	must(t, q.login("writer", key))
	member := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	guest := getPage(t, q.app, "/anonymous", 200, member).Result().Cookies()[0]
	memberCSRF := q.sign("form", member.Value, "")
	guestCSRF := q.sign("form", guest.Value, "")

	post := func(path string, form url.Values, status int, cookies ...*http.Cookie) string {
		t.Helper()
		r := httptest.NewRequest("POST", q.origin+path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", q.origin)
		for _, cookie := range cookies {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		q.app.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s: got HTTP %d, want %d", path, w.Code, status)
		}
		if status == 200 && !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
			t.Fatalf("%s: unexpected content type %q", path, w.Header().Get("Content-Type"))
		}
		return w.Body.String()
	}

	draft := url.Values{"csrf": {memberCSRF}, "title": {"Input <output>"}, "text": {"**bold** and `code`"}}
	html := post("/submit/preview", draft, 200, member)
	if !strings.Contains(html, "Input &lt;output&gt;") || !strings.Contains(html, string(body(draft.Get("text")))) {
		t.Fatal("preview differs from the public text formatting")
	}
	long := strings.Repeat("界", 5000)
	if !strings.Contains(post("/submit/preview", url.Values{"csrf": {memberCSRF}, "text": {long}}, 200, member), long) {
		t.Fatal("long draft was truncated")
	}
	for field, value := range map[string]string{
		"title": strings.Repeat("a", 141),
		"text":  strings.Repeat("a", 5001),
		"url":   "https://example.org/" + strings.Repeat("a", 2048),
	} {
		form := url.Values{"csrf": {memberCSRF}, field: {value}}
		post("/submit/preview", form, 400, member)
	}

	link := "https://example.org/article"
	anon := url.Values{"csrf": {guestCSRF}, "url": {link}}
	post("/submit/preview", anon, 401, guest)
	if !strings.Contains(post("/anonymous/preview", anon, 200, guest, member), link) {
		t.Fatal("link-only preview omitted the URL")
	}
	anon.Set("csrf", memberCSRF)
	post("/anonymous/preview", anon, 403, guest, member)
	anon.Set("csrf", guestCSRF)
	anon.Set("title", "Anonymous story")
	anon.Set("pass", q.issue("pass", "", now))
	post("/anonymous/preview", anon, 200, guest, member)
	balance(t, s, "writer", 4096)
	if seq, err := s.do("GET", s.prefix+"seq"); err != nil || seq != nil {
		t.Fatalf("preview allocated a post: seq=%v err=%v", seq, err)
	}
	post("/anonymous", anon, 303, guest, member)
	balance(t, s, "writer", 4096)
	post("/submit", draft, 303, member)
	balance(t, s, "writer", 4092)
}
