package main

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gomodule/redigo/redis"
)

func unhideForm(id, root, revision int64) url.Values {
	return url.Values{"decision": {"unhide"}, "id": {num(id)}, "root": {num(root)}, "revision": {num(revision)}}
}

func TestUnhideComment(t *testing.T) {
	s, now, key := moderatorFixture(t)
	story := &item{Sub: "music", content: content{Title: "Thread"}}
	_, err := s.insert(story, "operator", "", "", now)
	must(t, err)
	for i, name := range []string{"david", "operator", "operator"} {
		parent := int64(i + 1)
		_, err = s.insert(&item{Root: 1, Parent: parent, content: content{Text: "Reply " + num(parent)}}, name, "", "", now)
		must(t, err)
	}
	q := authorRequest(t, s, "alice", now)
	must(t, q.login("alice", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	_, err = s.run(moderate, "edit", now, "operator", 3, "", 0, "Updated text", "")
	must(t, err)
	hide := url.Values{"decision": {"remove"}, "id": {"3"}}
	must(t, q.decide(hide))
	view := func(path string) string { return getPage(t, q.app, path, 200, session).Body.String() }
	if body := view(story.Permalink()); !strings.Contains(body, `href="/review?id=3"`) || strings.Contains(body, "Updated text") {
		t.Fatal("hidden placeholder missing moderator control or exposing text")
	}
	if body := view("/review?id=3"); !strings.Contains(body, `value="unhide"`) || !strings.Contains(body, `name="revision" value="1"`) || strings.Contains(body, "Updated text") {
		t.Fatal("incorrect hidden moderation page")
	}
	if body := getPage(t, q.app, story.Permalink(), 200, nil).Body.String(); strings.Contains(body, "Updated text") || strings.Contains(body, "/review?id=3") {
		t.Fatal("hidden text or moderation control visible to guests")
	}
	form := unhideForm(3, 1, 1)
	refused(t, authorRequest(t, s, "elena", now).post("/review", form))
	refused(t, q.decide(unhideForm(3, 2, 1)))
	q.w = httptest.NewRecorder()
	must(t, q.post("/review", form))
	if q.w.Header().Get("Location") != "/item/1#c3" {
		t.Fatal("wrong return link")
	}
	refused(t, q.decide(form))
	if body := view(story.Permalink()); strings.Count(body, "Updated text") != 1 || !strings.Contains(body, "Reply 3") || !strings.Contains(body, "3 comments") {
		t.Fatal("restoration changed text, reply tree or count")
	}
	check := func(keys ...string) {
		t.Helper()
		for _, k := range keys {
			seq, err := redis.Int64(s.do("ZSCORE", s.prefix+k, 3))
			must(t, err)
			if seq != 3 {
				t.Fatalf("incorrect original sequence in %s", k)
			}
		}
	}
	check("comments:music", "by:operator", "by-comments:operator", "activity:operator", "answers:2", "replies:david", "direct:david", "alerts:david")
	user, err := s.lookup("operator")
	must(t, err)
	if user.Accepted != 3 {
		t.Fatal("author count not restored exactly once")
	}
	log := getPage(t, q.app, "/modlog?sub=music", 200, nil).Body.String()
	if strings.Count(log, `unhid <a href="/item/1#c3"`) != 1 || strings.Contains(log, "Updated text") {
		t.Fatal("incorrect public log")
	}
	_, err = s.do("ZREM", s.prefix+"alerts:david", 3)
	must(t, err)
	must(t, q.decide(hide))
	refused(t, q.decide(form)) // A new hide supersedes the first confirmation.
	must(t, authorRequest(t, s, "operator", now).decide(unhideForm(3, 1, 2)))
	check("answers:2", "replies:david", "direct:david")
	n, err := redis.Int(s.do("ZCARD", s.prefix+"alerts:david"))
	must(t, err)
	if n != 0 {
		t.Fatal("unhide marked a read reply unread")
	}
}

func TestUnhideScopeAndRetention(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	_, err := s.insert(&item{Sub: "music", content: content{Title: "Story"}}, "operator", "", "", now)
	must(t, err)
	_, err = s.run(storySubscription, "subscribe", now, "alice", 1)
	must(t, err)
	for i, author := range []string{"operator", "operator", "elena", "operator"} {
		it := &item{Root: 1, Parent: 1, content: content{Text: "Reply"}}
		if i == 0 {
			it.Author = "ghost-abcdef"
		}
		_, err = s.insert(it, author, "", "", now)
		must(t, err)
		if i == 1 {
			_, err = s.run(moderate, "delete", now, author, it.ID, "", 0)
		} else {
			_, err = s.run(moderate, "remove", now, "alice", it.ID)
		}
		must(t, err)
	}
	_, err = s.do("HDEL", s.prefix+"i:2", "hide_revision") // A comment hidden before this feature.
	must(t, err)
	_, err = s.do("HSET", s.prefix+"u:david", "mod:music", 1)
	must(t, err)
	admin := authorRequest(t, s, "david", now)
	_, err = s.do("HDEL", s.prefix+"u:david", "mod:music")
	must(t, err)
	refused(t, admin.decide(unhideForm(2, 1, 0)))
	_, err = s.do("HSET", s.prefix+"u:david", "mod:", 1)
	must(t, err)
	refused(t, authorRequest(t, s, "david", now).decide(unhideForm(2, 1, 0)))
	mod := authorRequest(t, s, "alice", now)
	must(t, mod.decide(unhideForm(2, 1, 0)))
	p := &page{request: mod, Path: "/replies"}
	must(t, p.replies(1, url.Values{"show": {"subscribed"}}))
	if len(p.Items) != 1 || p.Items[0].ID != 2 || !p.Items[0].Anonymous() {
		t.Fatal("anonymous subscription reply missing")
	}
	refused(t, mod.decide(unhideForm(3, 1, 0)))
	u, err := s.lookup("elena")
	must(t, err)
	must(t, s.retireAccount(u, now, ""))
	refused(t, mod.decide(unhideForm(4, 1, 1)))
	d, key, slot := s.location(&item{ID: 5, Root: 1})
	c := d.pool.Get()
	_, err = c.Do(d.del, key, slot)
	c.Close()
	must(t, err)
	refused(t, mod.decide(unhideForm(5, 1, 1)))
	must(t, mod.decide(url.Values{"decision": {"remove"}, "id": {"1"}}))
	refused(t, mod.decide(unhideForm(1, 1, 0)))
	refused(t, mod.decide(unhideForm(4, 1, 1)))
}
