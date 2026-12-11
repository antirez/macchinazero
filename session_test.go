package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func TestSessionRenewal(t *testing.T) {
	s := testStore(t)
	key := founder(t, s, "reader")
	q := authorRequest(t, s, "reader", time.Now().Unix())
	must(t, q.login("reader", key))
	first := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	if first.MaxAge != 400*86400 {
		t.Fatal("wrong cookie lifetime")
	}
	index := s.prefix + "sessions:reader"
	record := func(c *http.Cookie) string { return s.prefix + "session:" + digest(c.Value) }
	ttl := func(key string) int {
		t.Helper()
		n, err := redis.Int(s.do("TTL", key))
		must(t, err)
		return n
	}
	if ttl(record(first)) < sessionTTL-5 {
		t.Fatal("short Redis lifetime")
	}
	if len(getPage(t, q.app, "/", 200, first).Result().Cookies()) != 0 {
		t.Fatal("new session rotated twice")
	}

	// The production format before renewable sign-in lacked a deadline
	// and a CSRF field. A form from that version must keep working.
	old := "reader:" + q.User.generation()
	_, err := s.do("SET", record(first), old, "EX", 30*86400)
	must(t, err)
	_, err = s.do("EXPIRE", index, 30*86400)
	must(t, err)
	for path, status := range map[string]int{"/rss": 200, "/static/site.css": 200, "/missing": 404, "/anonymous": 200} {
		for _, c := range getPage(t, q.app, path, status, first).Result().Cookies() {
			if c.Name == first.Name {
				t.Fatal("renewal outside signed-in page", path)
			}
		}
	}
	post := func(c *http.Cookie, path string, form url.Values, want int) {
		t.Helper()
		form.Set("csrf", q.CSRF)
		r := httptest.NewRequest("POST", q.origin+path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", q.origin)
		r.AddCookie(c)
		w := httptest.NewRecorder()
		q.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s got %d, want %d", path, w.Code, want)
		}
		if path != "/logout" && len(w.Result().Cookies()) != 0 {
			t.Fatal("background request renewed session")
		}
	}
	post(first, "/replies/read", url.Values{}, 200)
	view := func() *http.Cookie {
		t.Helper()
		w := getPage(t, q.app, "/account", 200, first)
		c := w.Result().Cookies()
		if len(c) != 1 || c[0].Name != first.Name || c[0].MaxAge != sessionTTL || !c[0].Secure || !c[0].HttpOnly ||
			c[0].SameSite != http.SameSiteLaxMode || c[0].Value == first.Value || !strings.Contains(w.Body.String(), q.CSRF) {
			t.Fatal("incorrect renewal")
		}
		return c[0]
	}
	next := view()
	// Simulate a lost response and a retry days later. The same replacement
	// gets a full lifetime, while the original still expires as scheduled.
	_, err = s.do("EXPIRE", record(next), sessionTTL-3*86400)
	must(t, err)
	_, err = s.do("EXPIRE", index, sessionTTL-3*86400)
	must(t, err)
	if ttl(record(first)) < 29*86400 || view().Value != next.Value {
		t.Fatal("lost response invalidated the browser")
	}
	if ttl(record(first)) > 30*86400 {
		t.Fatal("retry extended the old token")
	}
	if ttl(index) < sessionTTL-5 || ttl(record(next)) < sessionTTL-5 {
		t.Fatal("cookie outlived its backing record")
	}
	ids, err := redis.Strings(s.do("ZRANGE", index, 0, -1))
	must(t, err)
	if len(ids) != 1 || ids[0] != digest(next.Value) {
		t.Fatal("renewal consumed a login slot")
	}
	// Submitting from an existing tab proves receipt. Only now should the
	// old token's remaining lifetime shrink to cover concurrent loads.
	post(next, "/account/links", url.Values{"headline": {"external"}, "tab": {"new"}}, 303)
	if n := ttl(record(first)); n < 1 || n > 120 {
		t.Fatalf("invalid overlap %d", n)
	}
	if view().Value != next.Value {
		t.Fatal("another tab obtained a different token")
	}
	post(first, "/logout", url.Values{}, 303)
	for _, c := range []*http.Cookie{first, next} {
		if ttl(record(c)) != -2 {
			t.Fatal("logout left a session behind")
		}
		getPage(t, q.app, "/account", 303, c)
	}
}

func TestSessionRenewalRevocation(t *testing.T) {
	s := testStore(t)
	key := founder(t, s, "reader")
	now := time.Now().Unix()
	start := func() *http.Cookie {
		t.Helper()
		q := authorRequest(t, s, "reader", now-2*sessionRenewal)
		must(t, q.login("reader", key))
		return q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	}
	first, other := start(), start()
	q := authorRequest(t, s, "reader", now)
	q.r.AddCookie(first)
	q.CSRF = q.sign("form", first.Value, "")
	must(t, q.renewSession())
	next := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	for _, id := range []string{next.Value, other.Value} {
		active, err := s.session(id)
		must(t, err)
		if active == nil {
			t.Fatal("renewal lost a device")
		}
	}
	q.w = httptest.NewRecorder()
	refused(t, q.post("/logout", url.Values{"scope": {"all"}, "key": {"wrong"}}))
	must(t, q.post("/logout", url.Values{"scope": {"all"}, "key": {key}}))
	q.w = httptest.NewRecorder()
	must(t, q.renewSession())
	if len(q.w.(*httptest.ResponseRecorder).Result().Cookies()) != 0 {
		t.Fatal("stale render renewed a revoked session")
	}
	for _, id := range []string{first.Value, next.Value, other.Value} {
		active, err := s.session(id)
		must(t, err)
		if active != nil {
			t.Fatal("logout everywhere left a device active")
		}
	}
}
