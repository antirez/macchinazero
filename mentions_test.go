package main

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func TestMentionSyntax(t *testing.T) {
	for _, tc := range [][2]string{
		{"u/Alice, @bob! (u/ABC_123) **u/Alice**\n@alice", "alice bob abc_123"},
		{"u/ab u/_bad u/abcdefghijklmno17 u/nameé u/name.org u/name@site.com", ""},
		{">@alice\nx@alice @alice.example (+@alice) (@bob) path/u/abc /u/abc u/jim/path", ""},
		{"https://example.org/u/name [label u/name](https://a.org) `u/name`", ""},
		{"    code @alice\n```go\nu/bob\n```\n- @abc", "abc"},
		{"## u/name\n> @alice\n@123user and u/name.", "name alice 123user"},
	} {
		got, _, err := mentionCandidates(tc[0], true)
		must(t, err)
		if got != tc[1] {
			t.Errorf("%q candidates %q, want %q", tc[0], got, tc[1])
		}
	}
	text := strings.Repeat("u/reader ", 40)
	for i := int64(1); i <= 15; i++ {
		text += " u/name" + num(i)
	}
	_, _, err := mentionCandidates(text, true)
	must(t, err)
	_, _, err = mentionCandidates(text+" u/extra", true)
	refused(t, err)
}

func TestTitleMentionsArePlainText(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	founder(t, s, "reader")
	q := authorRequest(t, s, "reader", now)
	story := &item{content: content{Title: "@reader u/reader #retro s/retro", Text: "Untagged body"}}
	_, err := s.insert(story, "writer", "", "", now)
	must(t, err)
	for _, path := range []string{"/", story.Permalink()} {
		html := getPage(t, q.app, path, 200, nil).Body.String()
		if !strings.Contains(html, ">@reader u/reader #retro s/retro</a>") || strings.Contains(html, `class="mention"`) {
			t.Errorf("non-literal story title on %s", path)
		}
	}
	count, err := redis.Int(s.do("EXISTS", s.prefix+"mentions:reader", s.prefix+"alerts:reader"))
	must(t, err)
	if count != 0 {
		t.Fatal("a title triggered an inbox entry")
	}
}

func TestTitleOnlyEditPreservesMentions(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	founder(t, s, "reader")
	story := &item{content: content{Title: "Original", Text: "Hello @reader, @newmember and #retro"}}
	_, err := s.insert(story, "writer", "", "", now)
	must(t, err)
	// Newly registered names must not turn old text into links or alerts.
	founder(t, s, "newmember")
	_, err = s.do("ZADD", s.prefix+"subs", now, "retro")
	must(t, err)
	writer := authorRequest(t, s, "writer", now)
	for _, form := range []url.Values{
		{"id": {num(story.ID)}, "version": {"0"}, "title": {"New title"}},
		{"id": {num(story.ID)}, "version": {"1"}, "title": {"Another title"}, "text": {story.Text}},
	} {
		writer.w = httptest.NewRecorder()
		must(t, writer.changeItem("/edit", form))
		got, err := s.get(story.ID, "")
		must(t, err)
		if got.Title != form.Get("title") || got.mentions != "reader" || len(got.communityTags) != 0 {
			t.Fatalf("unexpected title or links: %q, %q, %v", got.Title, got.mentions, got.communityTags)
		}
	}
	for name, want := range map[string]int{"reader": 1, "newmember": 0} {
		n, err := redis.Int(s.do("ZCARD", s.prefix+"alerts:"+name))
		must(t, err)
		if n != want {
			t.Errorf("%s has %d alerts, want %d", name, n, want)
		}
	}
}

func TestRemoveNameKeepsIndependentMentions(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	policyThread(t, s, now-deleteWindow-480)
	writer := authorRequest(t, s, "writer", now)
	// Comment 4 is a plain reply. Only the two later replies also tag the writer.
	for _, text := range []string{"Seen by u/writer", "Unread for u/writer"} {
		reply := &item{Root: 1, Parent: 3, content: content{Text: text}}
		_, err := s.insert(reply, "other", "", "", now)
		must(t, err)
	}
	must(t, writer.readReplies(url.Values{"id": {"5"}}))
	writer.w = httptest.NewRecorder()
	must(t, writer.post("/anonymize", url.Values{"id": {"3"}, "version": {"0"}, "confirm": {"anonymize"}}))
	for key, want := range map[string]string{"direct": "", "replies": "", "mentions": "5 6", "alerts": "6"} {
		ids, err := redis.Strings(s.do("ZRANGE", s.prefix+key+":writer", 0, -1))
		must(t, err)
		if strings.Join(ids, " ") != want {
			t.Errorf("%s after name removal = %v, want %q", key, ids, want)
		}
	}

	// A top-level comment can mention the story's author independently.
	_, err := s.insert(&item{Root: 1, Parent: 1, content: content{Text: "For u/reader"}}, "other", "", "", now)
	must(t, err)
	reader := authorRequest(t, s, "reader", now)
	must(t, reader.post("/anonymize", url.Values{"id": {"1"}, "version": {"0"}, "confirm": {"anonymize"}}))
	for index, want := range map[string]string{"replies:reader": "", "mentions:reader": "7", "alerts:reader": "7", "responses:1": "2 7"} {
		ids, err := redis.Strings(s.do("ZRANGE", s.prefix+index, 0, -1))
		must(t, err)
		if strings.Join(ids, " ") != want {
			t.Errorf("%s after story name removal = %v, want %q", index, ids, want)
		}
	}
}

func TestMentionsInbox(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	key := founder(t, s, "reader")
	founder(t, s, "writer")
	founder(t, s, "other")
	reader := authorRequest(t, s, "reader", now)
	writer := authorRequest(t, s, "writer", now)
	must(t, reader.login("reader", key))
	session := reader.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	view := func(path string) string { return getPage(t, reader.app, path, 200, session).Body.String() }
	check := func(unread, mentions int) {
		t.Helper()
		count, err := reader.unreadReplies()
		must(t, err)
		n, err := redis.Int(s.do("ZCARD", s.prefix+"mentions:reader"))
		must(t, err)
		if count != unread || n != mentions {
			t.Fatalf("unread %d, mentions %d, want %d and %d", count, n, unread, mentions)
		}
	}
	publish := func(author string, parent int64, title, text string) *item {
		t.Helper()
		it := &item{Parent: parent, content: content{Title: title, Text: text}}
		if parent != 0 {
			it.Root = 1
		}
		_, err := s.insert(it, author, "", "", now)
		must(t, err)
		return it
	}
	edit := func(it *item, version, title, text string) {
		t.Helper()
		writer.w = httptest.NewRecorder()
		must(t, writer.changeItem("/edit", url.Values{"id": {num(it.ID)}, "version": {version}, "title": {title}, "text": {text}}))
	}
	ack := func(it *item) {
		t.Helper()
		reader.w = httptest.NewRecorder()
		must(t, reader.readReplies(url.Values{"id": {num(it.ID)}}))
	}
	moderateItem := func(op string, it *item, version int) {
		t.Helper()
		_, err := s.run(moderate, op, now, "other", it.ID, it.Root, version)
		must(t, err)
	}
	story := publish("writer", 0, "Question for u/Reader @other", "Thanks @reader, u/unknown. `u/other`")
	check(1, 1)
	const link = `<a class="mention" href="/u/reader">u/reader</a>`
	thread := getPage(t, reader.app, story.Permalink(), 200, nil).Body.String()
	if strings.Count(thread, link) != 1 || !strings.Contains(thread, ">Question for u/Reader @other</a>") || strings.Contains(thread, `href="/u/unknown"`) || strings.Contains(thread, `href="/u/other"`) {
		t.Error("only existing users in the story body outside code should be linked")
	}
	if strings.Contains(view("/"), `data-unread="1"`) || !strings.Contains(view(story.Permalink()), `data-unread="1"`) {
		t.Error("only the discussion and replies pages should acknowledge story mentions")
	}
	parent := publish("other", 1, "", "Not the reader's comment")
	nested := publish("writer", parent.ID, "", "Nested u/reader and @reader")
	mine := publish("reader", 1, "", "I am u/reader")
	direct := publish("writer", mine.ID, "", "Direct u/reader")
	check(3, 3)
	for _, path := range []string{"/replies", "/replies?show=mentions", "/replies?show=all"} {
		html := view(path)
		if strings.Count(html, `data-unread="`) != 3 || strings.Count(html, `class="story"`) != 1 || strings.Count(html, "Nested ") != 1 || strings.Count(html, "Direct ") != 1 {
			t.Errorf("wrong story, reply or receipt count on %s", path)
		}
	}
	ack(story)
	edit(story, "0", "Updated title", "Still @reader")
	check(2, 3)
	edit(story, "1", "New title @reader", "No more tags")
	check(2, 2)
	edit(story, "2", "New title", "Again u/reader")
	check(3, 3)
	edit(direct, "0", "", "Direct without the tag")
	check(3, 2) // Removing a mention cannot acknowledge the direct reply.
	ack(direct)
	moderateItem("remove", nested, 0)
	check(1, 1)
	moderateItem("unhide", nested, 1)
	check(2, 2)
	ack(nested)
	moderateItem("remove", nested, 0)
	moderateItem("unhide", nested, 2)
	check(1, 2)
	_, err := s.run(moderate, "delete", now, "writer", nested.ID, "", 0)
	must(t, err)
	check(1, 1)
	ack(story)
	subscribe := func(op string) {
		t.Helper()
		_, err := s.run(storySubscription, op, now, "reader", story.ID)
		must(t, err)
	}
	subscribe("subscribe")
	tagged := publish("writer", 1, "", "Subscribed u/reader")
	publish("writer", 1, "", "Another tag @reader")
	check(2, 3)
	if strings.Count(view("/replies?show=all"), "Another tag") != 1 {
		t.Error("duplicate subscription and mention")
	}
	edit(tagged, "0", "", "No longer tagged")
	check(2, 2)
	subscribe("unsubscribe")
	check(1, 2)
	moderateItem("remove", story, 0)
	must(t, s.finishModeration())
	check(0, 0)
}

func TestMentionDeliveryAfterAcknowledgement(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	founder(t, s, "reader")
	q := authorRequest(t, s, "reader", now)
	story := &item{content: content{Title: "Watched"}}
	_, err := s.insert(story, "writer", "", "", now)
	must(t, err)
	_, err = s.run(storySubscription, "subscribe", now, "reader", story.ID)
	must(t, err)
	// Put the reader beyond the first batch of subscribers.
	for i := range 64 {
		_, err = s.do("ZADD", s.prefix+"watchers:"+num(story.ID), 0, "other"+num(int64(i)))
		must(t, err)
	}
	reply := &item{Root: story.ID, Parent: story.ID, content: content{Text: "Try this u/reader"}}
	_, err = s.insert(reply, "writer", "", "", now)
	must(t, err)
	edited := &item{Root: story.ID, Parent: story.ID, content: content{Text: "Also u/reader"}}
	_, err = s.insert(edited, "writer", "", "", now)
	must(t, err)
	must(t, q.readReplies(url.Values{"id": {num(reply.ID), num(edited.ID)}}))
	writer := authorRequest(t, s, "writer", now)
	must(t, writer.changeItem("/edit", url.Values{"id": {num(edited.ID)}, "version": {"0"}, "text": {"Revised"}}))
	must(t, s.finishModeration())
	if count, err := q.unreadReplies(); err != nil || count != 0 {
		t.Fatal("late delivery replayed a read mention")
	}
	n, err := redis.Int(s.do("EXISTS", s.prefix+"i:"+num(reply.ID)+":early-reads", s.prefix+"i:"+num(edited.ID)+":early-reads"))
	must(t, err)
	if n != 0 {
		t.Fatal("completed deliveries retained early reads")
	}
}

func TestMentionRetirement(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	for _, name := range []string{"writer", "reader", "other"} {
		founder(t, s, name)
	}
	story := &item{content: content{Title: "Title", Text: "u/writer u/reader @other"}}
	_, err := s.insert(story, "writer", "", "", now)
	must(t, err)
	reader, err := s.lookup("reader")
	must(t, err)
	must(t, s.retireAccount(reader, now, ""))
	drainDeletion(t, s, now)
	got, err := s.get(story.ID, "")
	must(t, err)
	if got.mentions != "writer other" || got.Text != story.Text {
		t.Fatalf("unexpected mentions after retirement: %q, %q", got.mentions, got.Text)
	}
	writer, err := s.lookup("writer")
	must(t, err)
	must(t, s.retireAccount(writer, now, ""))
	drainDeletion(t, s, now)
	got, err = s.get(story.ID, "")
	must(t, err)
	if !got.Anonymous() || got.mentions != "other" || got.Text != story.Text {
		t.Fatal("retained story lost its content or linked to a retired profile")
	}
	// Earlier account closures erased stories. Only that story's mention
	// should disappear when a pre-retention job finishes.
	founder(t, s, "legacy")
	_, err = s.insert(&item{content: content{Title: "Earlier", Text: "u/other"}}, "legacy", "", "", now)
	must(t, err)
	legacy, err := s.lookup("legacy")
	must(t, err)
	must(t, s.retireWithScope(legacy, now, "", "all"))
	drainDeletion(t, s, now)
	for _, k := range []string{"mentions:other", "alerts:other"} {
		ids, err := redis.Strings(s.do("ZRANGE", s.prefix+k, 0, -1))
		must(t, err)
		if len(ids) != 1 || ids[0] != num(story.ID) {
			t.Errorf("%s should contain only the retained story, got %v", k, ids)
		}
	}
}

func TestCommunityMentions(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	founder(t, s, "reader")
	founder(t, s, "other")
	q := authorRequest(t, s, "writer", now)
	_, err := s.do("ZADD", s.prefix+"subs", now, "retro", now, "reader", now, "123")
	must(t, err)
	_, err = s.run(communities, "propose", now, "reader", "pending", 1)
	must(t, err)
	_, err = s.do("ZADD", s.prefix+"proposals", now-proposalLifetime, "expired")
	must(t, err)
	post := &item{content: content{Title: "#reader s/reader @reader", Text: "In #Retro and s/READER, (s/pending) or s/123.\n#123 #expired s/missing `#reader` https://example.com/s/reader"}}
	_, err = s.insert(post, "writer", "", "", now)
	must(t, err)
	comment := &item{Root: post.ID, Parent: post.ID, content: content{Text: "Try #reader and s/retro. C# sup#retro #retro_name\n```\n#retro\n```"}}
	_, err = s.insert(comment, "other", "", "", now)
	must(t, err)
	checkLinks := func(id int64, want ...string) {
		t.Helper()
		it, err := s.get(id, "")
		must(t, err)
		html := string(it.BodyHTML())
		if strings.Count(html, `class="mention"`) != len(want) {
			t.Fatalf("unexpected links in %s", html)
		}
		for _, name := range want {
			if !strings.Contains(html, `<a class="mention" href="/`+name+`">`+name+`</a>`) {
				t.Errorf("missing %s in %s", name, html)
			}
		}
	}
	checkLinks(post.ID, "s/retro", "s/reader", "s/pending", "s/123")
	checkLinks(comment.ID, "s/reader", "s/retro")
	checkInbox := func(want int) {
		t.Helper()
		for _, index := range []string{"mentions:reader", "alerts:reader", "mentions:retro", "alerts:retro"} {
			n, err := redis.Int(s.do("ZCARD", s.prefix+index))
			must(t, err)
			expected := 0
			if strings.HasSuffix(index, ":reader") {
				expected = want
			}
			if n != expected {
				t.Errorf("%s has %d entries, want %d", index, n, expected)
			}
		}
	}
	checkInbox(0)
	edit := func(version, text string) {
		t.Helper()
		q.w = httptest.NewRecorder()
		must(t, q.changeItem("/edit", url.Values{"id": {num(post.ID)}, "version": {version}, "title": {post.Title}, "text": {text}}))
	}
	edit("0", "Hi @reader, have you seen #reader?")
	checkLinks(post.ID, "u/reader", "s/reader")
	checkInbox(1)
	edit("1", "Just s/retro")
	checkLinks(post.ID, "s/retro")
	checkInbox(0)
	edit("2", "Plain text")
	if n, err := redis.Int(s.do("HEXISTS", s.prefix+"i:"+num(post.ID), "community_tags")); err != nil || n != 0 {
		t.Fatal("stale community names after edit")
	}
}

func TestCommunityMentionSuggestions(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	key := founder(t, s, "reader")
	founder(t, s, "other")
	run := func(op, user, sub string) {
		t.Helper()
		_, err := s.run(communities, op, now, user, sub, 1)
		must(t, err)
	}
	run("propose", "reader", "design")
	run("back", "other", "design")
	run("propose", "other", "art")
	run("back", "reader", "art")
	run("unsubscribe", "reader", "art")
	run("propose", "reader", "pending")
	run("propose", "other", "absent")
	_, err := s.do("ZADD", s.prefix+"subs", now, "zoo", now, "music", now, "adminonly")
	must(t, err)
	// An original creator may no longer be on the active team.
	_, err = s.do("RPUSH", s.prefix+"founders:music", "reader")
	must(t, err)
	_, err = s.do("HSET", s.prefix+"u:reader", "mod:adminonly", "1")
	must(t, err)
	_, err = s.do("HDEL", s.prefix+"u:reader", "creator:pending")
	must(t, err)
	must(t, s.upgrade(creatorUpgrade))
	must(t, s.upgrade(creatorUpgrade))
	run("subscribe", "reader", "zoo")
	q := authorRequest(t, s, "reader", now)
	must(t, q.login("reader", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	check := func(want string) {
		t.Helper()
		html := getPage(t, q.app, "/submit", 200, session).Body.String()
		if !strings.Contains(html, `data-communities="`+want+`"`) {
			t.Errorf("expected suggestions %q", want)
		}
	}
	check("design zoo music pending art")
	run("withdraw", "reader", "pending")
	check("design zoo music art")
	run("unsubscribe", "reader", "design")
	check("zoo design music art")
	if q.User.FounderOf("music") {
		t.Fatal("original credit must not confer founder powers")
	}
}
