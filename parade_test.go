package main

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func TestAvatarParade(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	key := founder(t, s, "alice")
	alice := authorRequest(t, s, "alice", now)
	must(t, alice.login("alice", key))
	cookie := alice.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	_, err := s.run(accounts, "register", now, "bob", digest(token()), token(), "local", "local", 192)
	must(t, err)
	bob := authorRequest(t, s, "bob", now)
	guest := func(path string) string { return getPage(t, alice.app, path, 200, nil).Body.String() }
	art := defaultAvatar("pixel")
	drawing := string(avatar("alice", art))
	form := url.Values{"action": {"save"}, "version": {"0"}, "art": {art}}
	submit := func() error { return alice.post("/account/avatar", form) }
	must(t, submit())
	refused(t, submit()) // stale draft
	if !strings.Contains(getPage(t, alice.app, "/account", 200, cookie).Body.String(), art) ||
		strings.Contains(strings.SplitN(guest("/u/alice"), "<h1>", 2)[0], drawing) || strings.Contains(guest("/parade"), drawing) {
		t.Fatal("draft missing or leaked")
	}
	form.Set("version", "1")
	form.Set("action", "publish")
	form.Set("caption", strings.Repeat("x", 141))
	refused(t, submit())
	form.Set("caption", "<hello>")
	must(t, submit())
	form.Set("version", "2")
	refused(t, submit())
	form.Set("art", defaultAvatar("alice"))
	must(t, submit())
	feed := guest("/parade")
	if !strings.Contains(feed, drawing) || !strings.Contains(feed, "&lt;hello&gt;") || strings.Contains(strings.SplitN(guest("/u/alice"), "<h1>", 2)[0], drawing) {
		t.Fatal("missing snapshot or stale public drawing")
	}
	root, err := s.get(1, "")
	must(t, err)
	if root.Drawing != art || root.Sub != paradeSub || root.Title != "<hello>" || !strings.Contains(feed, root.Permalink()) {
		t.Fatal("missing native story")
	}
	if strings.Contains(guest("/"), drawing) || strings.Contains(guest("/new"), drawing) {
		t.Fatal("Parade appeared on Home")
	}
	for _, path := range []string{"/parade?show=new", root.Permalink()} {
		if !strings.Contains(guest(path), drawing) {
			t.Fatal("missing snapshot on", path)
		}
	}
	vote := url.Values{"action": {"up"}, "id": {"1"}}
	refused(t, alice.post("/vote", vote))
	must(t, bob.post("/vote", vote))
	voted, err := s.get(1, "bob")
	must(t, err)
	if voted.Score != 1 || !voted.Undo {
		t.Fatal("vote was not pending")
	}
	vote.Set("action", "undo")
	must(t, bob.post("/vote", vote))
	comment := func(q *request, parent, body string) error {
		return q.post("/comment", url.Values{"root": {"1"}, "parent": {parent}, "text": {body}, "comment_policy": {"1"}, "byline": {"named"}})
	}
	must(t, comment(bob, "1", "<reply>"))
	must(t, comment(alice, "3", "nested answer"))
	thread := guest(root.Permalink())
	if !strings.Contains(thread, "&lt;reply&gt;") || !strings.Contains(thread, "nested answer") || !strings.Contains(thread, `id="c4"`) {
		t.Fatal("missing native discussion")
	}
	reply, err := s.get(4, "")
	must(t, err)
	if reply.Parent != 3 || reply.Root != 1 || reply.Sub != paradeSub {
		t.Fatal("incorrect reply scope")
	}
	if !strings.Contains(guest("/parade?show=comments"), "nested answer") || strings.Contains(guest("/comments"), "nested answer") {
		t.Fatal("comments escaped Parade")
	}
	if !strings.Contains(getPage(t, alice.app, "/parade", 200, cookie).Body.String(), "/delete?id=1") {
		t.Fatal("missing author controls")
	}
	balance(t, s, "bob", 41)
	refused(t, alice.post("/edit", url.Values{"id": {"1"}, "version": {"0"}, "title": {"Replace the snapshot"}}))
	must(t, alice.post("/delete", url.Values{"id": {"1"}, "version": {"0"}, "confirm": {"yes"}}))
	removed, err := s.get(1, "")
	must(t, err)
	if removed.Status != "discussion" || removed.Drawing != "" || removed.Caption != "" || !strings.Contains(guest(removed.Permalink()), "nested answer") {
		t.Fatal("drawing retained or discussion lost")
	}
}

func TestParadeUpgrade(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "operator")
	for i := 1; i <= 35; i++ {
		name := "artist" + num(int64(i))
		_, err := s.do("ZADD", s.prefix+"members", i+1, name)
		must(t, err)
		_, err = s.do("HSET", s.prefix+"u:"+name, "created", now, "avatar", defaultAvatar("custom"))
		must(t, err)
		_, err = s.do("SET", s.prefix+"avatar-draft:"+name, defaultAvatar("private"))
		must(t, err)
	}
	_, err := s.do("HSET", s.prefix+"u:artist1", "avatar_locked", 1)
	must(t, err)
	_, err = s.run(paradeUpgrade)
	must(t, err)
	must(t, s.upgrade(paradeUpgrade))
	must(t, s.upgrade(paradeUpgrade))
	count, err := redis.Int(s.do("ZCARD", s.prefix+"new:"+paradeSub))
	must(t, err)
	if count != 34 {
		t.Fatalf("imported %d drawings", count)
	}
	q := authorRequest(t, s, "operator", now)
	page := getPage(t, q.app, "/parade?page=2", 200, nil).Body.String()
	if strings.Count(page, "Imported at launch") != 34-feedSize || strings.Contains(page, string(avatar("", defaultAvatar("private")))) {
		t.Fatal("incorrect imported page")
	}
	must(t, q.post("/account/avatar", url.Values{"action": {"lock"}, "previous": {defaultAvatar("custom")}, "name": {"artist2"}}))
	getPage(t, q.app, "/item/1", 404, nil)
}

func BenchmarkParadePage(b *testing.B) {
	s := testStore(b)
	for i := 1; i <= feedSize; i++ {
		name := "artist" + num(int64(i))
		_, err := s.do("ZADD", s.prefix+"members", i, name)
		must(b, err)
		_, err = s.do("HSET", s.prefix+"u:"+name, "created", 1, "avatar", defaultAvatar(name))
		must(b, err)
	}
	must(b, s.upgrade(paradeUpgrade))
	q := &request{app: &app{store: s}, Now: time.Now().Unix(), r: httptest.NewRequest("GET", "/parade", nil)}
	b.ReportAllocs()
	for b.Loop() {
		page := &page{request: q, Path: "/parade", View: "feed"}
		err := page.feed("top:"+paradeSub, 1)
		if err != nil || len(page.Items) != feedSize {
			b.Fatalf("unexpected page size %d: %v", len(page.Items), err)
		}
	}
}

func TestAvatarDraftPrivacy(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	key := founder(t, s, "alice")
	founder(t, s, "bob")
	alice := authorRequest(t, s, "alice", now)
	bob := authorRequest(t, s, "bob", now)
	art := defaultAvatar("private")
	form := url.Values{"action": {"save"}, "art": {art}, "version": {"0"}}
	must(t, alice.post("/account/avatar", form))
	if other, err := bob.avatarDraft(); err != nil || other != "" {
		t.Fatal("draft visible to another editor", err)
	}
	export := authorRequest(t, s, "alice", now)
	must(t, export.exportAccount(url.Values{"key": {key}}))
	var data struct {
		Account accountExport
		Posts   []exportedPost
	}
	must(t, json.Unmarshal(export.w.(*httptest.ResponseRecorder).Body.Bytes(), &data))
	if data.Account.AvatarDraft != art || len(data.Posts) != 0 {
		t.Fatal("incorrect private export")
	}
	form.Set("version", "1")
	form.Set("art", defaultAvatar("alice"))
	must(t, alice.post("/account/avatar", form))
	if got, err := alice.avatarDraft(); err != nil || got != "" {
		t.Fatal("restore retained draft", err)
	}
	// Same pixels as when the first tab opened, but its revision has expired.
	form.Set("art", art)
	form.Set("version", "0")
	refused(t, alice.post("/account/avatar", form))
	form.Set("version", "2")
	must(t, alice.post("/account/avatar", form))
	must(t, s.retireAccount(alice.User, now, ""))
	if got, err := alice.avatarDraft(); err != nil || got != "" {
		t.Fatal("draft survived retirement", err)
	}
}

func TestParadeRestrictions(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "alice")
	founder(t, s, "bob")
	alice := authorRequest(t, s, "alice", now)
	bob := authorRequest(t, s, "bob", now)
	form := url.Values{"action": {"publish"}, "art": {defaultAvatar("custom")}, "version": {"0"}}
	must(t, alice.post("/account/avatar", form))
	_, err := s.do("HSET", s.prefix+"u:bob", "blocked:", now+3600)
	must(t, err)
	refused(t, bob.post("/account/avatar", form))
	refused(t, bob.post("/vote", url.Values{"action": {"up"}, "id": {"1"}}))
	refused(t, bob.post("/comment", url.Values{"root": {"1"}, "parent": {"1"}, "text": {"hello"}, "comment_policy": {"1"}, "byline": {"named"}}))
	refused(t, alice.checkCommunity(paradeSub))
	_, err = s.insert(&item{Sub: paradeSub, content: content{Title: "Not an avatar"}}, "alice", "", "", now)
	refused(t, err)
}

func TestParadeRetirement(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "artist")
	founder(t, s, "reader")
	artist := authorRequest(t, s, "artist", now)
	reader := authorRequest(t, s, "reader", now)
	art := defaultAvatar("sprite")
	must(t, artist.post("/account/avatar", url.Values{"action": {"publish"}, "art": {art}, "caption": {"My sprite"}, "version": {"0"}}))
	balance(t, s, "artist", 4096)
	must(t, reader.post("/story/subscribe", url.Values{"id": {"1"}, "action": {"subscribe"}}))
	must(t, reader.post("/comment", url.Values{"root": {"1"}, "parent": {"1"}, "text": {"still here"}, "comment_policy": {"1"}, "byline": {"named"}}))
	assertHidden := func() {
		t.Helper()
		post, err := s.get(1, "")
		must(t, err)
		if post.Drawing != "" || post.Caption != "" || post.Status != "discussion" || post.Author != "" {
			t.Fatal("retained public drawing")
		}
		if !strings.Contains(getPage(t, reader.app, post.Permalink(), 200, nil).Body.String(), "still here") {
			t.Fatal("lost reply")
		}
	}
	must(t, s.retireAccount(artist.User, now, ""))
	assertHidden()
	drainDeletion(t, s, now)
	assertHidden()
}

func TestParadeRanking(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "artist")
	founder(t, s, "voter")
	q := authorRequest(t, s, "artist", now)
	for i, art := range []string{defaultAvatar("first"), defaultAvatar("second")} {
		must(t, q.post("/account/avatar", url.Values{"action": {"publish"}, "art": {art}, "version": {num(int64(i))}}))
	}
	_, err := s.run(votes, "up", now, "voter", 1)
	must(t, err)
	_, err = s.run(votes, "settle", now+180)
	must(t, err)
	for path, want := range map[string]string{"/parade": "i1", "/parade?show=new": "i2"} {
		html := getPage(t, q.app, path, 200, nil).Body.String()
		_, first, found := strings.Cut(html, `<article class="story" id="`)
		if !found || !strings.HasPrefix(first, want+`"`) {
			t.Fatal("unexpected ordering", path)
		}
	}
}
