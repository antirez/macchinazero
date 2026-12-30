package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func roomRequest(t *testing.T, q *request, fields ...string) chatUpdate {
	t.Helper()
	f := url.Values{}
	for i := 0; i < len(fields); i += 2 {
		f.Set(fields[i], fields[i+1])
	}
	rec := httptest.NewRecorder()
	q.w = rec
	must(t, q.chatSync(f))
	var v chatUpdate
	must(t, json.Unmarshal(rec.Body.Bytes(), &v))
	return v
}

func TestChatSpacing(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{"one\ntwo\n\nthree", "one\ntwo\n\nthree"},
		{"one\n\u200b\n\u2800\n \t \n\n\u3164\ntwo", "one\n\ntwo"},
		{"one\u2028\u2029\u2028two", "one\n\ntwo"},
		{"one\r\n\r\n \t\r\n    \r\ntwo", "one\n\ntwo"},
		{"one\n\n\n> quote\n\n\ntwo", "one\n\n<q>quote</q>\ntwo"},
		{fence + "\none\n\n\nthree\n" + fence, "<pre><code>one\n\n\nthree</code></pre>"},
		{"    one\n    \n    \n    three", "<pre><code>one\n\n\nthree</code></pre>"},
	} {
		if got := string(chatBody(tc.text)); got != tc.want {
			t.Errorf("chat %q => %q, want %q", tc.text, got, tc.want)
		}
	}
}

func TestHomeChat(t *testing.T) {
	s, now, key := moderatorFixture(t)
	volatile := testStore(t)
	room := &chatRoom{pool: volatile.primary}
	a, b, mod := authorRequest(t, s, "alice", now), authorRequest(t, s, "david", now), authorRequest(t, s, "operator", now)
	a.room, b.room, mod.room = room, room, room
	grantChatPass(t, s, "alice", "david")
	must(t, a.login("alice", key))
	cookie := a.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	getPage(t, a.app, "/chat", 303, nil)
	html := getPage(t, a.app, "/chat", 200, cookie).Body.String()
	if !strings.Contains(html, `data-release="`+webRelease+`"`) {
		t.Fatal("missing chat release")
	}
	for _, asset := range []string{"chat.js", "chat.css", "chat-mentions.js", "chat-ban.js", "chat-images.js", "app.js", "controls.js"} {
		if !strings.Contains(html, "/static/"+asset+"?v="+webRelease+`"`) {
			t.Errorf("%s does not use the current release", asset)
		}
	}
	if !strings.Contains(html, `id="chat" data-csrf=`) || strings.Contains(html, "data-moderator") {
		t.Fatal("wrong room or permissions")
	}
	if strings.Contains(getPage(t, a.app, "/s/music", 200, cookie).Body.String(), `href="/chat"`) {
		t.Fatal("chat in a community")
	}
	req := httptest.NewRequest("POST", a.origin+"/chat/sync", strings.NewReader("op=send&text=hello&csrf=wrong"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", a.origin)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	a.ServeHTTP(rec, req)
	if rec.Header().Get("X-MZ-Release") != webRelease {
		t.Fatal("missing chat release on sync")
	}
	if rec.Code != http.StatusForbidden {
		t.Fatal("CSRF", rec.Code)
	}
	v := roomRequest(t, a, "op", "read")
	if v.Active != 1 || v.First != "0-0" {
		t.Fatal(v)
	}
	const message = "Hello **there**\n\n\n<i>unsafe</i>"
	v = roomRequest(t, a, "op", "send", "text", message, "cursor", v.First)
	if len(v.Lines) != 1 || v.Active != 1 || !room.active.Load() {
		t.Fatal(v)
	}
	l := v.Lines[0]
	if l.Name != "alice" || l.Text != message || l.HTML != "Hello <strong>there</strong>\n\n&lt;i&gt;unsafe&lt;/i&gt;" || v.Avatars["alice"] == "" {
		t.Fatal(l)
	}
	if exists, err := redis.Bool(s.do("EXISTS", s.prefix+"chat:events", s.prefix+"chat:"+l.ID)); err != nil || exists {
		t.Fatal("chat persisted on the primary", err)
	}
	read := roomRequest(t, b, "op", "read")
	if read.Active != 2 || len(read.Lines) != 1 || read.Lines[0].ID != l.ID {
		t.Fatal(read)
	}
	msg := s.prefix + "chat:" + l.ID
	deadline, err := redis.Int64(volatile.do("PEXPIRETIME", msg))
	must(t, err)
	if deadline != -1 {
		t.Fatal("message expiry", deadline)
	}
	for i, k := range []string{"love", "thanks", ""} {
		x := roomRequest(t, b, "op", "react", "cursor", read.First, "id", l.ID, "kind", k)
		if len(x.Lines) != 1 || x.Lines[0].Mine != k || !x.Lines[0].Change {
			t.Fatal(x)
		}
		if i == 1 && x.Lines[0].Counts != [6]int{0, 0, 0, 1, 0, 0} {
			t.Fatal(x)
		}
		if i == 2 && x.Lines[0].Counts != [6]int{} {
			t.Fatal(x)
		}
		read.First = x.Cursor
	}
	if next, _ := redis.Int64(volatile.do("PEXPIRETIME", msg)); next != deadline {
		t.Fatal("reaction extended lifetime")
	}
	balance(t, s, "david", b.User.Balance)
	for _, f := range []url.Values{
		{"op": {"react"}, "id": {l.ID}, "kind": {"author"}},
		{"op": {"remove"}, "id": {l.ID}},
		{"op": {"older"}, "cursor": {"-"}},
		{"op": {"send"}, "text": {strings.Repeat("ø", 1601)}},
		{"op": {"send"}, "text": {"  "}},
		{"op": {"edit"}, "id": {l.ID}},
	} {
		refused(t, a.chatSync(f))
	}
	_, err = s.do("HSET", s.prefix+"u:david", "blocked:music", now+600)
	must(t, err)
	roomRequest(t, b, "op", "read")
	_, err = s.do("HSET", s.prefix+"u:david", "blocked:", now+600)
	must(t, err)
	for _, op := range []string{"read", "send", "react", "older"} {
		refused(t, b.chatSync(url.Values{"op": {op}, "text": {"hello"}, "cursor": {l.ID}, "id": {l.ID}, "kind": {"thanks"}}))
	}
	roomRequest(t, a, "op", "react", "id", l.ID, "kind", "love")
	roomRequest(t, mod, "op", "remove", "id", l.ID)
	gone := roomRequest(t, a, "op", "read", "cursor", v.Cursor)
	// An old client drops the original message only when Name is empty.
	notice := chatLine{ID: l.ID, Removed: true, Change: true}
	if len(gone.Lines) != 1 || gone.Lines[0] != notice || len(gone.Avatars) != 0 {
		t.Fatal(gone)
	}
	history := roomRequest(t, a, "op", "read")
	notice.Change = false
	if len(history.Lines) != 1 || history.Lines[0] != notice || len(history.Avatars) != 0 {
		t.Fatal("expected an anonymous removal notice", history)
	}
	if fields, err := redis.StringMap(volatile.do("HGETALL", msg)); err != nil || len(fields) != 1 || fields["removed"] != "1" {
		t.Fatal("expected only the removal marker", fields, err)
	}
	refused(t, a.chatSync(url.Values{"op": {"react"}, "id": {l.ID}, "kind": {"love"}}))
	refused(t, mod.chatSync(url.Values{"op": {"remove"}, "id": {l.ID}}))
	for range 3 {
		roomRequest(t, a, "op", "send", "text", "hello")
	}
	refused(t, a.chatSync(url.Values{"op": {"send"}, "text": {"too fast"}}))
}

func TestChatProfile(t *testing.T) {
	s, _, u := chatVoters(t, 2)
	_, err := s.do("DEL", s.prefix+"chat-pass:alice")
	must(t, err)
	_, err = s.do("HSET", s.prefix+"u:bruno", "bio", "Hello", "created", 1700000000)
	must(t, err)
	a := u[0]
	rec := httptest.NewRecorder()
	a.w = rec
	must(t, a.chatSync(url.Values{"op": {"profile"}, "target": {"bruno"}}))
	var card map[string]string
	must(t, json.Unmarshal(rec.Body.Bytes(), &card))
	if len(card) != 2 || card["Bio"] != "Hello" || card["Joined"] != "14 Nov 2023" {
		t.Fatal(card)
	}
	refused(t, a.chatSync(url.Values{"op": {"profile"}, "target": {"../alice"}}))
	_, err = s.do("SET", s.prefix+"chat-ban:alice", time.Now().Add(time.Hour).UnixMilli())
	must(t, err)
	refused(t, a.chatSync(url.Values{"op": {"profile"}, "target": {"bruno"}}))
}

func TestHomeChatMute(t *testing.T) {
	s, _, u := chatVoters(t, 3)
	a, b := u[0], u[1]
	_, err := s.do("DEL", s.prefix+"chat-pass:alice")
	must(t, err)
	_, err = s.do("HSET", s.prefix+"u:alice", "balance", 0)
	must(t, err)
	before := roomRequest(t, a, "op", "read")
	for _, target := range []string{"alice", "nobody", "../alice", "", "BOB"} {
		refused(t, a.chatSync(url.Values{"op": {"mute"}, "target": {target}}))
	}
	art := defaultAvatar("custom")
	_, err = s.do("HSET", s.prefix+"u:bruno", "avatar", art)
	must(t, err)
	m := roomRequest(t, a, "op", "mute", "target", "bruno", "revision", before.Revision)
	if m.Muted == nil || len(*m.Muted) != 1 || (*m.Muted)[0] != "bruno" || m.PassUntil != 0 || m.Revision == before.Revision {
		t.Fatal(m)
	}
	if m.Avatars["bruno"] != avatar("bruno", art) {
		t.Fatal("missing custom avatar for silenced user without messages")
	}
	same := roomRequest(t, a, "op", "mute", "target", "bruno", "revision", m.Revision)
	if len(same.Avatars) != 0 {
		t.Fatal("unchanged list resent avatars")
	}
	if same.Muted != nil || same.Revision != m.Revision {
		t.Fatal("non-idempotent mute", same)
	}
	if other := roomRequest(t, b, "op", "read"); other.Muted == nil || len(*other.Muted) != 0 {
		t.Fatal("mute leaked to target", other)
	}
	roomRequest(t, b, "op", "send", "text", "hello")
	otherTab := authorRequest(t, s, "alice", time.Now().Unix())
	otherTab.room = a.room
	if v := roomRequest(t, otherTab, "op", "read", "revision", before.Revision); v.Muted == nil || len(*v.Muted) != 1 {
		t.Fatal("second tab missed mute")
	}
	unmuted := roomRequest(t, otherTab, "op", "unmute", "target", "bruno", "revision", m.Revision)
	if unmuted.Muted == nil || len(*unmuted.Muted) != 0 || unmuted.Revision == m.Revision {
		t.Fatal("failed to clear last mute", unmuted)
	}
	if v := roomRequest(t, a, "op", "read", "revision", m.Revision); v.Muted == nil || len(*v.Muted) != 0 {
		t.Fatal("missed unmute")
	}
	balance(t, s, "alice", 0)
	refused(t, a.chatSync(url.Values{"op": {"send"}, "text": {"no"}}))
}

func TestHomeChatHistory(t *testing.T) {
	s := testStore(t)
	founder(t, s, "reader")
	q := authorRequest(t, s, "reader", time.Now().Unix())
	q.room = &chatRoom{pool: s.primary}
	p := s.prefix + "chat:"
	now := time.Now().UnixMilli()
	write := func(cmd string, args ...any) { _, err := s.do(cmd, args...); must(t, err) }
	for i := 0; i < 1000; i++ {
		id := num(now-7200000) + "-" + strconv.Itoa(i)
		write("XADD", p+"updates", id, "msg", "")
		write("XADD", p+"history", id, "msg", "")
		write("HSET", p+id, "author", "reader", "text", strconv.Itoa(i))
	}
	write("HSET", p+num(now-7200000)+"-0", "image", "large", "thumb", "small", "width", 32, "height", 24)
	v := roomRequest(t, q, "op", "read")
	seen := make(map[string]bool)
	cursor := v.First
	for {
		if len(v.Lines) > 48 {
			t.Fatal("oversized page")
		}
		for _, l := range v.Lines {
			if seen[l.Text] {
				t.Fatal("repeated or expired", l)
			}
			seen[l.Text] = true
		}
		if !v.More {
			break
		}
		v = roomRequest(t, q, "op", "older", "cursor", v.Cursor)
	}
	if len(seen) != 1000 {
		t.Fatal("incomplete", len(seen))
	}
	grantChatPass(t, s, "reader")
	head := num(now-7200000) + "-"
	for i := 0; i < 3; i++ {
		react := roomRequest(t, q, "op", "react", "id", head+"0", "kind", "love", "cursor", cursor)
		if len(react.Lines) != 1 || react.Oldest != head+"0" {
			t.Fatal("reaction displaced a message")
		}
		cursor = react.Cursor
	}
	last := roomRequest(t, q, "op", "send", "text", "catch up", "cursor", cursor)
	if exists, err := redis.Bool(s.do("EXISTS", p+head+"0")); err != nil || exists || last.Oldest != head+"1" {
		t.Fatal("oldest message, image or reactions survived rollover", err)
	}
	refused(t, q.chatSync(url.Values{"op": {"react"}, "id": {head + "0"}, "kind": {"love"}}))
	if len(last.Lines) != 1 || last.Lines[0].Text != "catch up" {
		t.Fatal(last)
	}
	write("PEXPIREAT", p+last.Cursor, now-1)
	refused(t, q.chatSync(url.Values{"op": {"react"}, "id": {last.Cursor}, "kind": {"love"}}))
	for _, line := range roomRequest(t, q, "op", "read").Lines {
		if line.ID == last.Cursor || line.Removed {
			t.Fatal("expired message mistaken for moderator removal", line)
		}
	}
	c := s.primary.Get()
	defer c.Close()
	_, err := chatScript.Do(c, p, "trim")
	must(t, err)
	if n, _ := redis.Int(c.Do("XLEN", p+"history")); n != 1000 {
		t.Fatal("stream trim", n)
	}
	write("XTRIM", p+"updates", "MAXLEN", 1)
	if stale := roomRequest(t, q, "op", "read", "cursor", cursor); !stale.Reset || stale.First != last.Cursor || !stale.More {
		t.Fatal("stale live cursor did not resync")
	}
}

func TestHomeChatTimedHistoryTransition(t *testing.T) {
	s := testStore(t)
	founder(t, s, "reader")
	q := authorRequest(t, s, "reader", time.Now().Unix())
	q.room = &chatRoom{pool: s.primary}
	p := s.prefix + "chat:"
	id := num(time.Now().UnixMilli()-3500000) + "-0"
	_, err := s.do("XADD", p+"events", id, "msg", "")
	must(t, err)
	_, err = s.do("HSET", p+id, "author", "reader", "text", "before upgrade")
	must(t, err)
	expiry := time.Now().UnixMilli() + 100000
	_, err = s.do("PEXPIREAT", p+id, expiry)
	must(t, err)
	old := roomRequest(t, q, "op", "read")
	if len(old.Lines) != 1 || old.Lines[0].ID != id {
		t.Fatal(old)
	}
	if n, err := redis.Int64(s.do("PEXPIRETIME", p+id)); err != nil || n != expiry {
		t.Fatal("old expiry changed", n, err)
	}
	tab := roomRequest(t, q, "op", "read", "cursor", id)
	if tab.Reset || tab.More || len(tab.Lines) != 0 || tab.Cursor != "0-0" {
		t.Fatal("old tab replayed history", tab)
	}
	grantChatPass(t, s, "reader")
	next := roomRequest(t, q, "op", "send", "text", "after upgrade", "cursor", old.First)
	tab = roomRequest(t, q, "op", "read", "cursor", id)
	if tab.Reset || len(tab.Lines) != 1 || tab.Lines[0].ID != next.Cursor {
		t.Fatal("old tab missed the first new message", tab)
	}
	if len(next.Lines) != 1 || next.Lines[0].Text != "after upgrade" {
		t.Fatal(next)
	}
	if n, err := redis.Int64(s.do("PEXPIRETIME", p+next.Cursor)); err != nil || n != -1 {
		t.Fatal("new message inherited expiry", n, err)
	}
}

func TestHomeChatAnnouncements(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	q := authorRequest(t, s, "operator", now)
	q.room = &chatRoom{pool: s.primary}
	story := &item{content: content{Title: "Home discussion"}}
	_, err := s.insert(story, "operator", "", "", now)
	must(t, err)
	other := &item{Sub: "music", content: content{Title: "Community discussion"}}
	_, err = s.insert(other, "operator", "", "", now)
	must(t, err)
	v := roomRequest(t, q, "op", "read")
	if v.News == nil || len(*v.News) != 1 || (*v.News)[0].URL != story.Permalink() {
		t.Fatal("wrong news", v.News)
	}
	if roomRequest(t, q, "op", "read", "revision", v.Revision).News != nil {
		t.Fatal("unchanged news reloaded")
	}
	_, err = s.do("HSET", s.prefix+"i:"+num(story.ID), "status", "removed")
	must(t, err)
	if len(*roomRequest(t, q, "op", "read").News) != 0 {
		t.Fatal("removed story")
	}
}

func TestHomeChatMentions(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	room := &chatRoom{pool: s.primary}
	a, b, mod := authorRequest(t, s, "alice", now), authorRequest(t, s, "david", now), authorRequest(t, s, "operator", now)
	a.room, b.room, mod.room = room, room, room
	grantChatPass(t, s, "alice", "david")
	first := roomRequest(t, a, "op", "send", "text", "original").Lines[0].ID
	key := s.prefix + "chat:" + first
	expires, err := redis.Int64(s.do("PEXPIRETIME", key))
	must(t, err)
	later := roomRequest(t, a, "op", "send", "text", "later")
	second := later.Lines[0].ID
	refs := "alice.0=" + first + ",alice.1=" + second
	reply := roomRequest(t, b, "op", "send", "text", "@alice then @alice", "refs", refs, "cursor", later.First)
	if len(reply.Lines) != 1 || reply.Lines[0].Refs != refs {
		t.Fatalf("wrong reply %#v", reply.Lines)
	}
	if next, _ := redis.Int64(s.do("PEXPIRETIME", key)); next != expires {
		t.Fatal("reply extended the original lifetime")
	}
	for _, invalid := range []string{"alice.0=foo", "alice.1=" + first + "\n", "alice.01=" + first, "alice.-2=" + first, "david.0=" + first, strings.Repeat("alice.0="+first+",", 8) + "alice.0=" + first} {
		refused(t, b.chatSync(url.Values{"op": {"send"}, "text": {"@alice"}, "refs": {invalid}}))
	}
	// A mismatched author or an expired pointer drops just the link.
	miss := roomRequest(t, b, "op", "send", "text", "@david @alice", "refs", "david.0="+first+",alice.0=1000000000000-0", "cursor", reply.Cursor)
	if len(miss.Lines) != 1 || miss.Lines[0].Refs != "" || miss.Lines[0].Text != "@david @alice" {
		t.Fatal(miss.Lines)
	}
	check := func(want string) {
		t.Helper()
		for _, line := range roomRequest(t, a, "op", "read").Lines {
			if line.ID == reply.Lines[0].ID {
				if line.Refs != want || line.Text != "@alice then @alice" {
					t.Fatal(line)
				}
				return
			}
		}
		t.Fatal("lost reply")
	}
	check(refs)
	roomRequest(t, mod, "op", "remove", "id", first)
	check("alice.1=" + second)
	_, err = s.do("PEXPIREAT", s.prefix+"chat:"+second, 1)
	must(t, err)
	check("")
}
