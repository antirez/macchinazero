package main

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func TestPostingCooldown(t *testing.T) {
	for _, lang := range []locale{english, italian} {
		t.Run(lang.code(), func(t *testing.T) { checkPostingCooldown(t, lang) })
	}
}

func checkPostingCooldown(t *testing.T, lang locale) {
	s := testStore(t)
	must(t, s.initLanguage(lang))
	message, heading := "You can post again in ", "Your draft"
	if lang == italian {
		message, heading = "Puoi pubblicare di nuovo tra ", "La tua bozza"
	}
	now := time.Now().Unix()
	key := founder(t, s, "writer")
	_, err := s.do("HDEL", s.prefix+"u:writer", "founder", "mod")
	must(t, err)
	q := authorRequest(t, s, "writer", now)
	must(t, q.login("writer", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	sid, err := s.session(session.Value)
	must(t, err)
	post := func(path, fragment string, f url.Values, want int) *httptest.ResponseRecorder {
		t.Helper()
		f.Set("csrf", sid.csrf)
		r := httptest.NewRequest("POST", q.origin+path, strings.NewReader(f.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", q.origin)
		r.Header.Set("X-Fragment", fragment)
		r.AddCookie(session)
		w := httptest.NewRecorder()
		q.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s (%q) got %d, want %d", path, fragment, w.Code, want)
		}
		if want == 201 && !strings.HasPrefix(w.Header().Get("Location"), "/item/") {
			t.Fatal("missing publication location")
		}
		return w
	}
	// A story and comment may be published back to back.
	story := url.Values{"title": {"Original story"}, "text": {"A story"}, "byline": {"named"}}
	post("/submit", "story", story, 201)
	comment := url.Values{"root": {"1"}, "parent": {"1"}, "text": {"A comment"}, "byline": {"named"}, "comment_policy": {"1"}}
	post("/comment", "comment", comment, 201)
	left := q.User.Balance - 5
	balance(t, s, "writer", left)

	comment.Set("parent", "2")
	comment.Set("byline", "anonymous")
	story.Set("title", "A second story")
	story.Set("url", "https://example.net/post")
	for _, tc := range []struct {
		path, kind string
		form       url.Values
		window     int64
		fields     []string
	}{
		{"/comment", "comment", comment, 30, []string{`name="root" value="1"`, `name="parent" value="2"`, `name="byline" value="anonymous"`}},
		{"/submit", "story", story, 600, []string{"A second story", "https://example.net/post", `name="byline" value="named"`}},
	} {
		f := tc.form
		f.Set("text", "\nHello </textarea> & voilà\n")
		w := post(tc.path, tc.kind, f, 429)
		wait := number(w.Header().Get("Retry-After"))
		if wait < tc.window-2 || wait > tc.window || !strings.HasPrefix(w.Body.String(), message) || w.Header().Get("Location") != "" {
			t.Fatalf("bad cooldown %s: %d", tc.kind, wait)
		}
		id, err := redis.Int64(s.do("GET", s.prefix+"seq"))
		must(t, err)
		root := id
		if tc.kind == "comment" {
			root = 1
		}
		checkBodyGone(t, s, &item{ID: id, Root: root})
		timer := s.prefix + "cool:" + tc.kind + ":writer"
		_, err = s.do("EXPIRE", timer, 5)
		must(t, err)
		w = post(tc.path, "", f, 429)
		wait = number(w.Header().Get("Retry-After"))
		if wait <= 0 || wait > 6 {
			t.Fatalf("retry restarted %s cooldown", tc.kind)
		}
		for _, field := range append(tc.fields, heading, message, "\n\nHello &lt;/textarea&gt; &amp; voilà\n", `data-retry-after="`+num(wait)+`"`) {
			if !strings.Contains(w.Body.String(), field) {
				t.Fatalf("missing retry field %q", field)
			}
		}
		balance(t, s, "writer", left)
		daily, err := redis.Int(s.do("GET", s.prefix+tc.kind+":writer:"+num(now/86400)))
		must(t, err)
		if daily != 1 {
			t.Fatal("rejected post counted against daily quota")
		}
		_, err = s.do("DEL", timer)
		must(t, err)
		w = post(tc.path, tc.kind, f, 201)
		if w.Header().Get("Retry-After") != "" {
			t.Fatal("unexpected cooldown after expiration")
		}
		if tc.kind == "comment" {
			left -= 12
			_, id, _ := strings.Cut(w.Header().Get("Location"), "#c")
			reply, err := s.get(number(id), "")
			must(t, err)
			if !reply.Anonymous() || reply.Parent != 2 || reply.Text != "Hello </textarea> & voilà" {
				t.Fatal("retry changed anonymous reply")
			}
		} else {
			left -= 4
		}
		balance(t, s, "writer", left)
	}
}
