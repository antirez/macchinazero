package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func TestPublicProfile(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "alice")
	founder(t, s, "editor")
	q := authorRequest(t, s, "alice", now)
	for _, link := range []string{"http://example.org", "https://bad@host.net", "https://bad..com", "https://[bad.host]", "https://abc.org:90000", "https://example.org/\u202e", "https://127.1", "https://-example.org", "javascript:alert(1)"} {
		_, err := profileURL(link)
		refused(t, err)
	}
	f := url.Values{"action": {"save"}, "version": {"0"}, "bio": {strings.Repeat("à", 161)}}
	refused(t, q.changeProfile(f))
	f.Set("bio", "<script>alert(1)</script> **plain**")
	f.Set("website", "https://EXAMPLE.org/studio")
	must(t, q.changeProfile(f))
	refused(t, q.changeProfile(f))
	html := getPage(t, q.app, "/u/alice", 200, nil).Body.String()
	if !strings.Contains(html, "&lt;script&gt;alert(1)&lt;/script&gt; **plain**") || !strings.Contains(html, `href="https://example.org/studio" dir="ltr" rel="ugc nofollow noopener noreferrer"`) {
		t.Fatal("unsafe or missing profile")
	}
	mod := authorRequest(t, s, "editor", now)
	f = url.Values{"action": {"lock"}, "version": {"1"}, "name": {"alice"}}
	refused(t, q.changeProfile(f))
	must(t, mod.changeProfile(f))
	locked := getPage(t, q.app, "/u/alice", 200, nil).Body.String()
	if strings.Contains(locked, "alert(1)") || strings.Contains(locked, "example.org/studio") {
		t.Fatal("moderated profile still exposes the bio or website")
	}
	_, err := s.run(profileChange, "save", "alice", "alice", "Return", "", "2")
	refused(t, err)
	f.Set("action", "unlock")
	f.Set("version", "2")
	must(t, mod.changeProfile(f))
	u, err := s.lookup("alice")
	must(t, err)
	if u.Bio != "" || u.Website != "" || u.ProfileLocked {
		t.Fatal("unlock restored removed text")
	}
}

func TestDeletedProfileVisibility(t *testing.T) {
	s, now, key := moderatorFixture(t)
	ownerKey := founder(t, s, "owner")
	_, err := s.do("HSET", s.prefix+"u:elena", "mod:", "admin")
	must(t, err)
	login := func(name, password string) *http.Cookie {
		t.Helper()
		q := authorRequest(t, s, name, now)
		must(t, q.login(name, password))
		return q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	}
	owner, admin, local := login("owner", ownerKey), login("elena", key), login("alice", key)
	_, err = s.run(accounts, "register", now, "reader", digest(key), token(), "reader", "reader", 192)
	must(t, err)
	reader := login("reader", key)
	q := authorRequest(t, s, "david", now)
	getPage(t, q.app, "/u/david", 200, admin)
	must(t, s.retireAccount(q.User, now, ""))
	check := func(path string, cookie *http.Cookie, deleted bool) {
		t.Helper()
		w := getPage(t, q.app, path, http.StatusNotFound, cookie)
		body := w.Body.String()
		if w.Header().Get("Cache-Control") != "private, no-store" || !strings.Contains(body, `name="robots" content="noindex"`) {
			t.Fatal("profile error must remain private and unindexed")
		}
		const badge = `<span class="mod-badge">PRIVATE</span>`
		const audience = "Only Home admins and founders see this notice."
		if strings.Contains(body, badge) != deleted || strings.Contains(body, audience) != deleted {
			t.Fatal("private moderation label must appear only on the Home admin and founder view")
		}
		if deleted {
			for _, text := range []string{"<h1>Deleted user</h1>", "The account for david was deleted.", "No deletion date was recorded.", "Everyone else sees “Page not found.”"} {
				if !strings.Contains(body, text) {
					t.Fatalf("missing %q in Home moderation notice", text)
				}
			}
		} else if !strings.Contains(body, "Page not found.") || strings.Contains(body, "Deleted user") || strings.Contains(body, "was deleted.") {
			t.Fatal("expected an ordinary 404")
		}
	}
	check("/u/david", admin, true)
	drainDeletion(t, s, now)
	for _, c := range []*http.Cookie{owner, admin} {
		check("/u/david", c, true)
		check("/u/david?show=comments", c, true)
		check("/u/neverregistered", c, false)
	}
	for _, c := range []*http.Cookie{nil, reader, local} {
		check("/u/david", c, false)
	}
	getPage(t, q.app, "/card/u/david.png", 404, admin)
	_, err = s.do("HDEL", s.prefix+"u:elena", "mod:")
	must(t, err)
	check("/u/david", admin, false)
}

func drainDeletion(t *testing.T, s *store, now int64) {
	t.Helper()
	for range 500 {
		more, err := s.eraseStep(now)
		must(t, err)
		if !more {
			return
		}
	}
	t.Fatal("cleanup failed to converge")
}

func TestAccountErasure(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	key := legacyFounder(t, s, "alice")
	founder(t, s, "bob")
	founder(t, s, "carol")
	q := authorRequest(t, s, "alice", now)
	must(t, q.login("alice", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	post := func(user string, root, parent int64, title, text string) *item {
		it := &item{Root: root, Parent: parent, content: content{Title: title, Text: text}}
		_, err := s.insert(it, user, "", "", now)
		must(t, err)
		return it
	}
	root := post("alice", 0, 0, "Obscure original title", "Private story")
	parent := post("bob", root.ID, root.ID, "", "Another member")
	comment := post("alice", root.ID, parent.ID, "", "Private comment")
	earlierComment(t, s, comment)
	reply := post("carol", root.ID, comment.ID, "", "Keep this reply")
	lone := post("alice", 0, 0, "No comments", "Also private")
	run := func(sc *redis.Script, args ...any) { t.Helper(); _, err := s.run(sc, args...); must(t, err) }
	run(moderate, "edit", now, "alice", comment.ID, "", 0, "Private edit", "")
	run(moderate, "pin", now, "bob", root.ID, "top", 0, 0)
	run(votes, "up", now, "alice", parent.ID)
	run(votes, "up", now, "bob", comment.ID)
	run(votes, "love", now, "alice", reply.ID)
	run(votes, "save", now, "alice", reply.ID)
	run(communities, "propose", now, "alice", "design", 1)
	run(communities, "back", now, "bob", "design")
	run(communities, "propose", now, "alice", "music", 3)
	run(communities, "back", now, "bob", "music")
	run(communities, "propose", now, "carol", "retro", 3)
	run(communities, "back", now, "alice", "retro")
	run(accounts, "send", now, "alice", "bob", 2, token())
	run(profileChange, "save", "alice", "alice", "Private bio", "https://example.org", "0")
	_, err := s.do("HSET", s.prefix+"u:alice", "telegram", "chat")
	must(t, err)
	for _, name := range []string{"tg:owner:chat", "backup:chat:alice", "tg:recover:alice"} {
		_, err := s.do("SET", s.prefix+name, "alice")
		must(t, err)
	}
	_, err = s.do("SADD", s.prefix+"chat-muted:alice", "bob")
	must(t, err)
	_, err = s.do("SADD", s.prefix+"chat-muted:bob", "alice")
	must(t, err)
	getPage(t, q.app, "/", 200, nil)
	page := getPage(t, q.app, "/account/delete", 200, session).Body.String()
	if !strings.Contains(page, "Permanently delete my account") {
		t.Fatal("missing confirmation")
	}
	u, err := s.lookup("alice")
	must(t, err)
	q.User = u
	q.w = httptest.NewRecorder()
	must(t, q.exportAccount(url.Values{"key": {key}}))
	data := q.w.(*httptest.ResponseRecorder).Body.String()
	if !json.Valid([]byte(data)) || !strings.Contains(data, `"MutedInChat":["bob"]`) || !strings.Contains(data, "Private edit") || strings.Contains(data, "Another member") || strings.Contains(data, u.keyHash) || strings.Contains(data, key) {
		t.Fatal("invalid or unsafe data export")
	}
	f := url.Values{"key": {"wrong"}, "confirmation": {q.issue("delete-account", q.deletionOwner(), now)}, "decision": {"delete"}}
	refused(t, q.deleteAccount(f))
	f.Set("key", key)
	f.Set("confirmation", q.issue("delete-account", q.deletionOwner(), now-601))
	refused(t, q.deleteAccount(f))
	// A tab opened before this release promised to erase the story.
	f.Set("confirmation", q.issue("delete-account", strings.TrimPrefix(q.deletionOwner(), "retain-stories."), now))
	refused(t, q.deleteAccount(f))
	f.Set("confirmation", q.issue("delete-account", q.deletionOwner(), now))
	q.w = httptest.NewRecorder()
	q.mirror = true
	must(t, q.deleteAccount(f))
	var receipt *http.Cookie
	for _, c := range q.w.(*httptest.ResponseRecorder).Result().Cookies() {
		if c.Name == q.cookieName("receipt") {
			receipt = c
		}
	}
	if receipt == nil {
		t.Fatal("no receipt")
	}
	getPage(t, q.app, "/account", 303, session)
	getPage(t, q.app, "/u/alice", 404, nil)
	getPage(t, q.app, "/card/u/alice.png", 404, nil)
	getPage(t, q.app, "/card"+root.Link()+".png", 200, nil)
	home := getPage(t, q.app, "/", 200, nil).Body.String()
	if !strings.Contains(home, "Obscure") || strings.Contains(home, "/u/alice") {
		t.Fatal("cached feed lost the story or retained the author")
	}
	_, err = s.createFounder("alice")
	refused(t, err)
	// Account revocation hides the comment before the worker erases its body.
	placeholder, err := s.get(comment.ID, "bob")
	must(t, err)
	if placeholder.Status != "deleted" || placeholder.Score != 0 || placeholder.Vote != "" || placeholder.Undo {
		t.Fatal("account deletion left a provisional vote on the placeholder")
	}
	run(votes, "settle", now+61)
	// Perform one batch, then resume without any client or request state.
	_, err = s.eraseStep(now)
	must(t, err)
	drainDeletion(t, s, now)
	checkBodyGone(t, s, comment)
	for _, original := range []*item{root, lone} {
		got, err := s.get(original.ID, "")
		must(t, err)
		if got.Status != "live" || !got.Anonymous() || got.content != original.content {
			t.Fatal("missing story before comment acceptance")
		}
	}
	getPage(t, q.app, lone.Permalink(), 200, nil)
	html := getPage(t, q.app, root.Permalink(), 200, nil).Body.String()
	for _, want := range []string{"Obscure original title", "Private story", "this comment was deleted", "Another member", "Keep this reply"} {
		if !strings.Contains(html, want) {
			t.Fatal("lost thread", want)
		}
	}
	for _, gone := range []string{"Private comment", "alice", "Private edit"} {
		if strings.Contains(html, gone) {
			t.Fatal("discussion leaked", gone)
		}
	}
	readRSS(t, q.app, root.Link()+"/rss", 2)
	readRSS(t, q.app, "/rss", 2)
	if strings.Contains(getPage(t, q.app, "/s/design", 200, nil).Body.String(), "/u/alice") {
		t.Fatal("founder still linked")
	}
	for _, k := range []string{"u:alice", "sessions:alice", "chat-muted:alice", "chat-muted:bob", "alerts:alice", "direct:alice", "direct:bob", "transactions:alice", "voting:alice", "saved:alice", "backup:chat:alice", "tg:owner:chat", "tg:recover:alice", "founders:music", "erasing", "erase:alice", "due", "by:alice", "by-stories:alice", "by-comments:alice", "activity:alice", "answers:2", "answers:3", "i:2:votes", "i:4:reactions"} {
		exists, err := redis.Bool(s.do("EXISTS", s.prefix+k))
		must(t, err)
		if exists {
			t.Error("surviving key", k)
		}
	}
	bob, err := s.lookup("bob")
	must(t, err)
	if bob.Balance != 4096-1-8+1 || bob.Held != 0 {
		t.Errorf("other member's funds: %+v", bob.Balance)
	}
	ledger, err := redis.Strings(s.do("LRANGE", s.prefix+"transactions:bob", 0, -1))
	must(t, err)
	if strings.Contains(strings.Join(ledger, " "), "alice") || !strings.Contains(strings.Join(ledger, " "), "[deleted]") {
		t.Fatal("transfer was not redacted")
	}
	status := func() string { return getPage(t, q.app, "/account/deleted", 200, receipt).Body.String() }
	if !strings.Contains(status(), "Deletion in progress") {
		t.Fatal("confirmed before durable receipts")
	}
	_, err = s.do("SET", s.prefix+"retired-synced", 2)
	must(t, err)
	if !strings.Contains(status(), "Account deleted") {
		t.Fatal("did not confirm after durable receipts")
	}
}

func TestPrivacyInbox(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "owner")
	founder(t, s, "other")
	q := authorRequest(t, s, "owner", now)
	q.operator = "owner"
	q.source = "daily"
	q.User = nil
	f := url.Values{"contact": {"reply@example.invalid"}, "message": {"Request <script>text</script>"}}
	must(t, q.post("/privacy/contact", f))
	markup := getPage(t, q.app, "/privacy", 200, nil).Body.String()
	if strings.Contains(markup, "reply@example.invalid") || !strings.Contains(markup, "/privacy/contact") {
		t.Fatal("request became public or form unavailable")
	}
	getPage(t, q.app, "/privacy/requests", 404, nil)
	other := authorRequest(t, s, "other", now)
	other.operator = "owner"
	refused(t, other.privacyAction("/privacy/requests", url.Values{"id": {"1"}}))
	q.User, _ = s.lookup("owner")
	p := &page{request: q, Path: "/privacy/requests"}
	must(t, p.privacyPage())
	if len(p.Notes) != 1 || p.Notes[0].Text != f.Get("message") {
		t.Fatal("missing private request")
	}
	id := p.Notes[0].ID
	_, err := s.do("HDEL", s.prefix+"u:owner", "mod")
	must(t, err)
	refused(t, q.privacyAction("/privacy/requests", url.Values{"id": {id}}))
	_, err = s.do("HSET", s.prefix+"u:owner", "mod", 1)
	must(t, err)
	q.w = httptest.NewRecorder()
	must(t, q.privacyAction("/privacy/requests", url.Values{"id": {id}}))
	n, err := redis.Int(s.do("EXISTS", s.prefix+"private-note:"+id, s.prefix+"privacy"))
	must(t, err)
	if n != 0 {
		t.Fatal("closed privacy request retained")
	}
}

func TestDeleteAuthorization(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	key := founder(t, s, "alice")
	q := authorRequest(t, s, "alice", now)
	q.CSRF = token()
	proof := q.issue("delete-account", q.deletionOwner(), now)
	f := url.Values{"key": {key}, "decision": {"cancel"}, "confirmation": {proof}}
	must(t, q.deleteAccount(f))
	f.Set("decision", "delete")
	old := q.CSRF
	q.CSRF = token()
	refused(t, q.deleteAccount(f))
	q.CSRF = old
	_, err := s.run(accounts, "rotate", now, "alice", digest(key), digest(token()))
	must(t, err)
	refused(t, q.deleteAccount(f))
	_, err = s.lookup("alice")
	must(t, err)
}

func TestErasureAcrossShards(t *testing.T) {
	a, b := testRedis(t), testRedis(t)
	s, err := openStore("range:", a, "2="+b)
	must(t, err)
	defer s.close()
	now := time.Now().Unix()
	founder(t, s, "first")
	legacyFounder(t, s, "second")
	one, two := &item{content: content{Title: "First"}}, &item{content: content{Title: "Second"}}
	for _, it := range []*item{one, two} {
		_, err = s.insert(it, "first", "", "", now)
		must(t, err)
	}
	comment := &item{Root: two.ID, Parent: two.ID, content: content{Text: "Original reply"}}
	_, err = s.insert(comment, "second", "", "", now)
	must(t, err)
	earlierComment(t, s, comment)
	_, err = s.run(moderate, "merge", now, "first", two.ID, "second", one.ID)
	must(t, err)
	user, err := s.lookup("second")
	must(t, err)
	must(t, s.retireAccount(user, now, ""))
	must(t, s.finishModeration())
	drainDeletion(t, s, now)
	checkBodyGone(t, s, comment)
	it, err := s.get(comment.ID, "")
	must(t, err)
	if it.Status != "deleted" || it.Author != "" || it.Root != one.ID {
		t.Fatal("merged comment not erased")
	}
}
