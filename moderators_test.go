package main

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func moderatorFixture(t *testing.T) (*store, int64, string) {
	t.Helper()
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "operator")
	key := token()
	for _, name := range []string{"alice", "bruno", "carol", "david", "elena"} {
		_, err := s.run(accounts, "register", now, name, digest(key), token(), name, name, 192)
		must(t, err)
	}
	for _, sub := range []string{"music", "home"} {
		for i, op := range []string{"propose", "back", "back"} {
			_, err := s.run(communities, op, now, []string{"alice", "bruno", "carol"}[i], sub, 2)
			must(t, err)
		}
	}
	return s, now, key
}

func TestModeratorVotes(t *testing.T) {
	s, now, key := moderatorFixture(t)
	role := func(user, op, target string, version int) error {
		_, err := s.run(changeRole, op, now, user, "music", target, version)
		return err
	}
	check := func(want bool) {
		t.Helper()
		u, err := s.lookup("david")
		must(t, err)
		if u.CanModerate("music") != want || u.CanModerate("") || u.CanModerate("home") || u.Mod || u.Founder {
			t.Fatal("wrong community scope")
		}
	}
	_, err := s.run(changeRole, "nominate", now, "operator", "missing", "david", 0)
	refused(t, err)
	refused(t, role("alice", "nominate", "alice", 0))
	refused(t, role("elena", "nominate", "david", 0))
	must(t, role("alice", "nominate", "david", 0))
	refused(t, role("alice", "approve", "david", 1))
	refused(t, role("elena", "approve", "david", 1))
	refused(t, role("bruno", "approve", "david", 0))
	check(false)
	q := authorRequest(t, s, "bruno", now)
	must(t, q.login("bruno", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	page := getPage(t, q.app, "/moderators?sub=music", 200, session).Body.String()
	if !strings.Contains(page, "1/2 votes") || !strings.Contains(page, "Approve and appoint") {
		t.Fatal("founder cannot see pending nomination")
	}
	must(t, role("alice", "withdraw", "david", 1))
	must(t, role("carol", "approve", "david", 2))
	check(false)
	must(t, role("bruno", "approve", "david", 3))
	check(true)
	// A local moderator may nominate but cannot supply a founding vote.
	must(t, role("david", "nominate", "elena", 4))
	refused(t, role("david", "approve", "elena", 5))
	must(t, role("bruno", "approve", "elena", 5))
	u, err := s.lookup("elena")
	must(t, err)
	if u.Reviewer() {
		t.Fatal("nomination counted as a founding vote")
	}
	refused(t, role("carol", "cancel", "elena", 6))
	must(t, role("david", "cancel", "elena", 6))
	refused(t, role("bruno", "remove", "david", 7))
	must(t, role("operator", "remove", "david", 7))
	check(false)
	refused(t, role("bruno", "approve", "david", 3))
	must(t, role("alice", "nominate", "david", 8))
	now += 7 * 86400
	refused(t, role("bruno", "approve", "david", 9))
	check(false)
}

func TestModeratorScope(t *testing.T) {
	s, now, key := moderatorFixture(t)
	post := func(sub string, root int64) *item {
		it := &item{Sub: sub, Root: root, Parent: root, content: content{Title: "Story", Text: "Post " + sub}}
		_, err := s.insert(it, "operator", "", "", now)
		must(t, err)
		return it
	}
	main, music, home := post("", 0), post("music", 0), post("home", 0)
	a, b := post("", main.ID), post("music", music.ID)
	for _, it := range []*item{a, b} {
		_, err := s.run(moderate, "report", now, "carol", it.ID, 1, false, "spam")
		must(t, err)
	}
	// The initial queue upgrade preserves report order and separates Home
	// from an actual community named #home.
	_, err := s.do("DEL", s.prefix+"check:", s.prefix+"check:music")
	must(t, err)
	must(t, s.upgrade(reviewUpgrade))
	must(t, s.upgrade(reviewUpgrade))
	_, err = s.run(changeRole, "nominate", now, "alice", "", "david", 0)
	refused(t, err)
	_, err = s.run(changeRole, "nominate", now, "operator", "", "david", 0)
	must(t, err)
	q := authorRequest(t, s, "david", now)
	must(t, q.login("david", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	view := func(path string) string { return getPage(t, q.app, path, 200, session).Body.String() }
	if !q.User.CanModerate("") || q.User.CanModerate("home") || q.User.Mod || q.User.Founder {
		t.Fatal("Home grant leaked")
	}
	if !strings.Contains(view("/review"), "id=\"c"+num(a.ID)+"\"") || strings.Contains(view("/review"), "Post music") {
		t.Fatal("wrong reports in Home queue")
	}
	for _, path := range []string{"/review?sub=music", "/review?id=" + num(b.ID), "/privacy/requests"} {
		getPage(t, q.app, path, 404, session)
	}
	if strings.Contains(view(music.Link()), "mod-link") || !strings.Contains(view(main.Link()), "mod-link") {
		t.Fatal("wrong moderation links")
	}
	for _, op := range []string{"remove", "keep"} {
		_, err = s.run(moderate, op, now, "david", b.ID, "")
		refused(t, err)
	}
	_, err = s.run(moderate, "pin", now, "david", home.ID, "top:home", 0, 0)
	refused(t, err)
	_, err = s.run(moderate, "merge", now, "david", main.ID, "", music.ID)
	refused(t, err)
	_, err = s.run(profileChange, "lock", "david", "elena", "", "", "0")
	refused(t, err)
	_, err = s.run(avatarChange, "lock", "david", "elena", "", "")
	refused(t, err)
	_, err = s.run(changeRole, "nominate", now, "david", "music", "elena", 0)
	refused(t, err)
	_, err = s.run(moderate, "keep", now, "david", a.ID, "")
	must(t, err)
	if strings.Contains(view("/review"), "Post ") {
		t.Fatal("resolved report remained in queue")
	}
	_, err = s.run(changeRole, "remove", now, "operator", "", "david", 1)
	must(t, err)
	refused(t, q.decide(url.Values{"decision": {"remove"}, "id": {num(main.ID)}}))
	getPage(t, q.app, "/review", 404, session)
}

func TestModeratorBadgesAndRetirement(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	role := func(actor, op, target string, v int) error {
		_, err := s.run(changeRole, op, now, actor, "music", target, v)
		return err
	}
	story := &item{Sub: "music", content: content{Title: "One"}}
	_, err := s.insert(story, "david", "", "", now)
	must(t, err)
	_, err = s.do("DEL", s.prefix+"cool:story:david")
	must(t, err)
	other := &item{Sub: "home", content: content{Title: "Two"}}
	_, err = s.insert(other, "david", "", "", now)
	must(t, err)
	must(t, role("alice", "nominate", "david", 0))
	must(t, role("carol", "approve", "david", 1))
	items, err := s.items([]int64{story.ID, other.ID}, "")
	must(t, err)
	if !items[0].Mod || items[1].Mod {
		t.Fatal("badge leaked across communities")
	}
	must(t, role("alice", "nominate", "elena", 2))
	for _, name := range []string{"alice", "david"} {
		u, err := s.lookup(name)
		must(t, err)
		must(t, s.retireAccount(u, now, ""))
		drainDeletion(t, s, now)
	}
	refused(t, role("bruno", "approve", "elena", 3))
	for _, key := range []string{"mods:music", "ballots:music"} {
		n, err := redis.Int(s.do("EXISTS", s.prefix+key))
		must(t, err)
		if n != 0 {
			t.Fatal("retained retired member", key)
		}
	}
}

func TestModeratorQueueAfterMerge(t *testing.T) {
	s, now, key := moderatorFixture(t)
	run := func(sc *redis.Script, args ...any) {
		t.Helper()
		_, err := s.run(sc, args...)
		must(t, err)
	}
	for i, sub := range []string{"music", "home"} {
		run(changeRole, "nominate", now, "alice", sub, "david", 0)
		run(changeRole, "approve", now, "carol", sub, "david", 1)
		root := &item{Sub: sub, content: content{Title: sub}}
		_, err := s.insert(root, "operator", "", "", now)
		must(t, err)
		if root.ID != int64(i+1) {
			t.Fatal("unexpected story id")
		}
	}
	reply := &item{Root: 1, Parent: 1, content: content{Text: "Review this"}}
	_, err := s.insert(reply, "operator", "", "", now)
	must(t, err)
	run(moderate, "report", now, "bruno", reply.ID, 1, false, "spam")
	q := authorRequest(t, s, "david", now)
	must(t, q.login("david", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	inQueue := func(sub string) bool {
		html := getPage(t, q.app, "/review?sub="+sub, 200, session).Body.String()
		return strings.Contains(html, "Review this") && strings.Contains(html, "Spam or advertising")
	}
	if !inQueue("music") || inQueue("home") {
		t.Fatal("wrong queue before merge")
	}
	// Being a moderator in both places still doesn't authorize moving a
	// discussion between two distinct communities.
	_, err = s.run(moderate, "merge", now, "david", 1, "", 2)
	refused(t, err)
	run(moderate, "merge", now, "operator", 1, "", 2)
	must(t, s.finishModeration())
	if inQueue("music") || !inQueue("home") {
		t.Fatal("wrong queue after merge")
	}
	run(moderate, "remove", now, "david", 2, "")
	must(t, s.finishModeration())
	for _, k := range []string{"check", "check:music", "check:home"} {
		n, err := redis.Int(s.do("ZCARD", s.prefix+k))
		must(t, err)
		if n != 0 {
			t.Fatal("report left behind", k)
		}
	}
}
