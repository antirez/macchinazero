package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func TestSiteTimeZone(t *testing.T) {
	s, now, key := moderatorFixture(t)
	for _, name := range timeZones {
		_, err := loadZone(name)
		must(t, err)
	}
	for _, name := range []string{"", "Local", "CET", "+01:00", "Europe/Unknown", "../Europe/Rome"} {
		if s.initTimeZone(name) == nil {
			t.Fatalf("accepted invalid zone %q", name)
		}
	}
	ownerKey := founder(t, s, "owner")
	story := &item{content: content{Title: "Site clock", Text: "Hello"}}
	_, err := s.insert(story, "owner", "", "", now)
	must(t, err)
	other, err := newApp(s, "https://example.test")
	must(t, err)
	check := func(name string) {
		t.Helper()
		loc, err := loadZone(name)
		must(t, err)
		stamp := time.Unix(now, 0).In(loc)
		for _, path := range []string{"/", story.Permalink(), "/about", "/rss"} {
			body := getPage(t, other, path, 200, nil).Body.String()
			want := `data-timezone="` + name + `"`
			if path == "/rss" {
				want = stamp.Format(time.RFC1123Z)
			}
			if !strings.Contains(body, want) || strings.Contains(body, "%!") {
				t.Fatalf("%s: missing %q or formatting error", path, want)
			}
			if path == story.Permalink() && !strings.Contains(body, stamp.Format(time.RFC3339)) {
				t.Errorf("stale structured date in %s", name)
			}
			if path == "/about" && !strings.Contains(body, "per day ("+name+")") {
				t.Errorf("incorrect site day %s", name)
			}
		}
	}
	check("UTC")
	must(t, s.initTimeZone("Europe/Rome"))
	must(t, s.initTimeZone("America/New_York"))
	check("Europe/Rome")
	post := func(name, secret, zone string, status int) {
		t.Helper()
		q := authorRequest(t, s, name, now)
		must(t, q.login(name, secret))
		c := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
		account := getPage(t, q.app, "/account", 200, c).Body.String()
		if strings.Contains(account, `action="/account/timezone"`) != (name == "owner") {
			t.Fatalf("incorrect permissions for %s", name)
		}
		form := url.Values{"timezone": {zone}, "csrf": {q.CSRF}}
		r := httptest.NewRequest(http.MethodPost, q.origin+"/account/timezone", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", q.origin)
		r.AddCookie(c)
		w := httptest.NewRecorder()
		q.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s: got %d want %d", name, w.Code, status)
		}
		if status == 303 && w.Header().Get("Location") != "/account?saved=timezone#site-settings" {
			t.Fatal("wrong settings redirect")
		}
	}
	post("alice", key, "UTC", 403)
	post("elena", key, "UTC", 403)
	post("owner", ownerKey, "Local", 400)
	check("Europe/Rome")
	post("owner", ownerKey, "Asia/Kathmandu", 303)
	check("Asia/Kathmandu")
	post("owner", ownerKey, "Asia/Kathmandu", 303)
	log := getPage(t, other, "/modlog", 200, nil).Body.String()
	if strings.Count(log, "changed the site time zone to") != 1 || !strings.Contains(log, ">Asia/Kathmandu</bdi>") {
		t.Fatal("wrong time zone log")
	}
	q := authorRequest(t, s, "owner", now)
	must(t, q.checkAccess(""))
	_, err = s.do("HDEL", s.prefix+"u:owner", "mod")
	must(t, err)
	refused(t, q.setTimeZone("UTC"))
	check("Asia/Kathmandu")
}

func TestSiteCalendar(t *testing.T) {
	for _, tc := range []struct{ zone, instant, local, start string }{
		{"Europe/Rome", "2026-03-29T01:30:00Z", "29 mar 2026, 03:30 CEST", "2026-03-28T23:00:00Z"},
		{"Europe/Rome", "2026-10-25T01:30:00Z", "25 ott 2026, 02:30 CET", "2026-10-24T22:00:00Z"},
		{"America/New_York", "2026-01-01T04:30:00Z", "31 dic 2025, 23:30 EST", "2025-12-31T05:00:00Z"},
		{"Asia/Kathmandu", "2026-12-31T18:15:00Z", "1 gen 2027, 00:00 UTC+05:45", "2026-12-31T18:15:00Z"},
		{"America/Santiago", "2026-09-06T12:30:00Z", "6 set 2026, 09:30 UTC-03:00", "2026-09-06T04:00:00Z"},
	} {
		loc, err := loadZone(tc.zone)
		must(t, err)
		at, err := time.Parse(time.RFC3339, tc.instant)
		must(t, err)
		q := &request{lang: italian, zone: loc, Now: at.Unix() + 8*86400}
		if got := q.DateTime(at.Unix()); got != tc.local {
			t.Errorf("%s: got %s want %s", tc.zone, got, tc.local)
		}
		if got := q.Age(at.Unix()); !strings.HasPrefix(tc.local, got+",") {
			t.Errorf("age fallback: %s", got)
		}
		if got := time.Unix(dayStart(at.In(loc)), 0).UTC().Format(time.RFC3339); got != tc.start {
			t.Errorf("%s: day started at %s want %s", tc.zone, got, tc.start)
		}
	}
}

func TestSiteMidnight(t *testing.T) {
	s, _, _ := moderatorFixture(t)
	// Switch from UTC to Rome when the local calendar is already a day
	// ahead. Today's usage must survive that change and the DST fallback.
	now := time.Date(2026, 10, 24, 22, 30, 0, 0, time.UTC).Unix()
	midnight := time.Date(2026, 10, 25, 23, 0, 0, 0, time.UTC).Unix()
	day := now / 86400
	key := s.prefix + "u:elena"
	_, err := s.do("HSET", key, "earned_day", day, "earned", 100, "balance", 50, "reading", 600, "next", now, "created", now-86400)
	must(t, err)
	_, err = s.do("SET", s.prefix+"story:elena:"+num(day), 4)
	must(t, err)
	q := authorRequest(t, s, "operator", now)
	must(t, q.setTimeZone("Europe/Rome"))
	// Before its next HTTP request the worker may still have the old zone.
	for _, when := range []int64{now, now + 5400, midnight - 1} {
		state, err := s.run(accounts, "reading", when, "elena")
		must(t, err)
		if state != "full" {
			t.Fatalf("limit reset before local midnight at %d", when)
		}
	}
	reader := authorRequest(t, s, "elena", midnight-1)
	must(t, reader.checkAccess(""))
	if reader.EarnedToday() != 100 {
		t.Fatal("lost earnings on zone change")
	}
	post := func(when int64) error {
		_, err := s.insert(&item{Author: "ghost-abc", content: content{Title: "A story"}}, "elena", "", "", when)
		return err
	}
	err = post(midnight - 1)
	if err == nil || !strings.Contains(err.Error(), "Daily posting") {
		t.Fatal("lost daily posting limit", err)
	}
	reader.Now = midnight
	if reader.EarnedToday() != 0 {
		t.Fatal("stale daily earnings")
	}
	must(t, post(midnight))
	state, err := s.run(accounts, "reading", midnight, "elena")
	must(t, err)
	if state != "ready" {
		t.Fatalf("expected a reset at local midnight, got %s", state)
	}
	active, err := redis.Int64(s.do("HGET", key, "active"))
	must(t, err)
	if active != midnight {
		t.Fatalf("anonymous activity %d, want local midnight %d", active, midnight)
	}
	receipt := history(t, reader)[0]
	if !receipt.DayOnly || receipt.Time%86400 != 0 || reader.ReceiptDay(receipt.Time) != "26 Oct 2026" {
		t.Fatalf("wrong anonymous receipt: %+v", receipt)
	}
	reader.zone, err = loadZone("America/Los_Angeles")
	must(t, err)
	if reader.ReceiptDay(receipt.Time) != "26 Oct 2026" {
		t.Fatal("moving site changed a date-only receipt")
	}
}

func TestSiteVoteSettlement(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	rome, err := loadZone("Europe/Rome")
	must(t, err)
	midnight := dayStart(time.Unix(now, 0).In(rome).AddDate(0, 0, 2))
	// The vote is cast on a capped day, but settles on a new site day
	// while UTC is still on the same calendar date.
	q := authorRequest(t, s, "operator", midnight-120)
	must(t, q.setTimeZone("Europe/Rome"))
	post := &item{content: content{Title: "Before midnight"}}
	_, err = s.insert(post, "david", "", "", midnight-100)
	must(t, err)
	old := (midnight - 1) / 86400
	_, err = s.do("SET", s.prefix+"pair:elena:david:"+num(old), 2)
	must(t, err)
	_, err = s.do("HSET", s.prefix+"u:david", "earned_day", old, "earned", 100)
	must(t, err)
	_, err = s.run(votes, "up", midnight-60, "elena", post.ID)
	must(t, err)
	// The background worker hasn't served a request since the change.
	s.zone.Store(time.UTC)
	_, err = s.run(votes, "settle", midnight)
	must(t, err)
	got, err := redis.Int64s(s.do("HMGET", s.prefix+"u:david", "earned_day", "earned"))
	must(t, err)
	if got[0] != old+1 || got[1] != 1 {
		t.Fatalf("vote did not earn a new day's reward: %v", got)
	}
}

func TestSiteSignupHour(t *testing.T) {
	a, err := newApp(testStore(t), "https://example.test")
	must(t, err)
	q := &request{app: a, ip: net.ParseIP("192.0.2.1")}
	for _, tc := range []struct{ zone, boundary string }{
		{"Asia/Kathmandu", "2026-07-01T18:15:00Z"},
		{"Europe/Rome", "2026-10-25T01:00:00Z"},
		{"Australia/Lord_Howe", "2026-04-04T15:00:00Z"},
	} {
		q.zone, err = loadZone(tc.zone)
		must(t, err)
		boundary, err := time.Parse(time.RFC3339, tc.boundary)
		must(t, err)
		q.Now = boundary.Unix() - 1
		before := q.signupNetwork()
		q.Now++
		after := q.signupNetwork()
		q.Now += 1799
		if after == before || after != q.signupNetwork() {
			t.Errorf("incorrect signup hour at %s in %s", tc.boundary, tc.zone)
		}
	}
}
