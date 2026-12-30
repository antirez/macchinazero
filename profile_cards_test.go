package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gomodule/redigo/redis"
)

func TestProfileCardVisibility(t *testing.T) {
	s, now, key := moderatorFixture(t)
	ownerKey := founder(t, s, "owner")
	_, err := s.do("HSET", s.prefix+"u:elena", "mod:", "admin")
	must(t, err)
	_, err = s.do("HDEL", s.prefix+"u:alice", "mod:home")
	must(t, err)
	_, err = s.run(accounts, "register", now, "reader", digest(key), token(), "reader", "reader", 192)
	must(t, err)
	login := func(name, pass string) *http.Cookie {
		t.Helper()
		q := authorRequest(t, s, name, now)
		must(t, q.login(name, pass))
		return q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	}
	admin, local, owner := login("elena", key), login("alice", key), login("owner", ownerKey)
	reader, subject := login("reader", key), login("david", key)
	q := authorRequest(t, s, "owner", now)
	q.CSRF = token()
	profile := func(c *http.Cookie) string {
		t.Helper()
		w := getPage(t, q.app, "/u/david?show=comments", 200, c)
		if w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal("cacheable profile")
		}
		body := w.Body.String()
		if strings.Contains(body, "Private detail") || strings.Contains(body, "· Harassment</span>") {
			t.Fatal("case details in profile")
		}
		_, summary, ok := strings.Cut(body, `<section class="profile-cards"`)
		if !ok {
			return ""
		}
		summary, _, _ = strings.Cut(summary, "</section>")
		return summary
	}
	if initial := profile(admin); !strings.Contains(initial, "0/3 active warnings") || !strings.Contains(initial, "No active ban") || strings.Contains(initial, "View history") {
		t.Fatal("incorrect clean profile", initial)
	}
	for range 2 {
		postCard(t, q, offerCard(t, q, "music", "david", "yellow", "", 0))
	}
	postCard(t, q, offerCard(t, q, "home", "david", "red", "permanent", 0))
	postCard(t, q, offerCard(t, q, "", "david", "red", "3600", 0))
	for _, c := range []*http.Cookie{nil, reader, subject} {
		if profile(c) != "" {
			t.Fatal("moderator data on public or own profile")
		}
	}
	for _, c := range []*http.Cookie{owner, admin} {
		body := profile(c)
		for _, marker := range []string{"PRIVATE", "Visible only to admins and founders", "2/3 active warnings", "Permanent ban", "Banned until " + q.lang.dateTime(now+3600), "/cards?sub=&amp;name=david#history", "/cards?sub=home&amp;name=david#history", "/cards?sub=music&amp;name=david#history", "View history (2)"} {
			if !strings.Contains(body, marker) {
				t.Fatalf("missing %q in %s", marker, body)
			}
		}
	}
	body := profile(local)
	if strings.Count(body, "scope-status") != 1 || !strings.Contains(body, "2/3 active warnings") || !strings.Contains(body, "sub=music") || strings.Contains(body, "Permanent ban") || strings.Contains(body, "Banned until") {
		t.Fatal("wrong community scope", body)
	}
	history := getPage(t, q.app, "/cards?sub=music&name=david", 200, local).Body.String()
	if !strings.Contains(history, `id="history"`) || !strings.Contains(history, "Private detail") {
		t.Fatal("missing history target")
	}
	getPage(t, q.app, "/cards?sub=home&name=david", 404, local)
	postCard(t, q, offerCard(t, q, "music", "david", "yellow", "", 0))
	if b := profile(local); !strings.Contains(b, "0/3 active warnings") || !strings.Contains(b, "Banned until "+q.lang.dateTime(now+7*86400)) {
		t.Fatal("third yellow", b)
	}
	postCard(t, q, reviewCard(t, q, url.Values{"op": {"revoke"}, "name": {"david"}, "id": {"5"}, "sub": {"music"}, "note": {"Reversed"}}))
	if b := profile(local); !strings.Contains(b, "2/3 active warnings") || !strings.Contains(b, "No local ban") || !strings.Contains(b, "View history (3)") {
		t.Fatal("revocation", b)
	}
	_, err = s.do("HSET", s.prefix+"u:alice", "blocked:music", now+600)
	must(t, err)
	if profile(local) != "" {
		t.Fatal("suspended moderator saw cases")
	}
	_, err = s.do("HDEL", s.prefix+"u:elena", "mod:")
	must(t, err)
	if profile(admin) != "" {
		t.Fatal("former Home admin saw cases")
	}
}

func TestProfileCardIndex(t *testing.T) {
	s, now, key := moderatorFixture(t)
	_, err := s.do("HSET", s.prefix+"u:elena", "mod:", "admin")
	must(t, err)
	q := authorRequest(t, s, "elena", now)
	must(t, q.login("elena", key))
	cookie := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	// Simulate pre-upgrade cards spanning several pages and gaps in the sequence.
	_, err = s.do("SET", s.prefix+"card-seq", 64)
	must(t, err)
	for i := range 10 {
		scope := fmt.Sprintf("area%02d", i)
		_, err = s.do("ZADD", s.prefix+"subs", now, scope)
		must(t, err)
		raw, err := json.Marshal(cardDecision{Kind: "yellow", Reason: 3, State: "0:0:"})
		must(t, err)
		_, err = s.run(cards, "issue", now-91*86400, "operator", scope, "david", raw)
		must(t, err)
	}
	index := s.prefix + "card-scopes:david"
	_, err = s.do("DEL", index)
	must(t, err)
	must(t, s.upgrade(cardScopesUpgrade))
	must(t, s.upgrade(cardScopesUpgrade))
	count, err := redis.Int(s.do("ZCARD", index))
	must(t, err)
	if count != 10 {
		t.Fatal("scope backfill", count)
	}
	first := getPage(t, q.app, "/u/david?show=stories", 200, cookie).Body.String()
	second := getPage(t, q.app, "/u/david?scopes=2&show=stories", 200, cookie).Body.String()
	if !strings.Contains(first, "scopes=2&amp;show=stories#moderation") || !strings.Contains(first, "/area09") || strings.Contains(first, "/area01") || !strings.Contains(second, "/area01") || strings.Contains(second, "/area09") || strings.Contains(second, "1/3 active warnings") || !strings.Contains(second, "View history (1)") {
		t.Fatal("history pagination or expiry")
	}
	_, err = s.run(cards, "clean", now+191*86400)
	must(t, err)
	count, err = redis.Int(s.do("ZCARD", index))
	must(t, err)
	if count != 0 {
		t.Fatal("purged cases left stale scope entries")
	}
}
