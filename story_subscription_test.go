package main

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func TestStorySubscriptions(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	key := founder(t, s, "reader")
	founder(t, s, "author")
	q := authorRequest(t, s, "reader", now)
	must(t, q.login("reader", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	view := func(path string) string { return getPage(t, q.app, path, 200, session).Body.String() }
	add := func(user string, root, parent int64, text string) *item {
		t.Helper()
		it := &item{Root: root, Parent: parent, content: content{Text: text}}
		if root == 0 {
			it.Title = text
		}
		_, err := s.insert(it, user, "", "", now)
		must(t, err)
		return it
	}
	story := add("author", 0, 0, "Watch this")
	mine := add("reader", 0, 0, "My own post")
	old := add("author", story.ID, story.ID, "Earlier comment")
	action := func(it *item, op string) error {
		q.w = httptest.NewRecorder()
		return q.post("/story/subscribe", url.Values{"id": {num(it.ID)}, "action": {op}, "next": {it.Link()}})
	}
	const subscribed = "/replies?show=subscribed"
	const all = "/replies?show=all"
	if !strings.Contains(view(story.Permalink()), `value="subscribe"`) || strings.Contains(view(mine.Permalink()), "/story/subscribe") ||
		strings.Contains(getPage(t, q.app, story.Permalink(), 200, nil).Body.String(), "/story/subscribe") {
		t.Fatal("incorrect subscription controls")
	}
	refused(t, action(mine, "subscribe"))
	refused(t, action(old, "subscribe"))
	refused(t, action(story, "unexpected"))
	must(t, action(story, "subscribe"))
	if got := q.w.Header().Get("Location"); got != story.Link()+"#comments" {
		t.Fatalf("subscription lost the reader's place: %q", got)
	}
	if !strings.Contains(view(story.Permalink()), `value="unsubscribe"`) || !strings.Contains(view(subscribed+"&manage=1"), "Watch this") {
		t.Fatal("missing unsubscribe control or quiet subscribed story")
	}
	first := add("author", story.ID, story.ID, "Another top level")
	must(t, action(story, "subscribe")) // Double click must preserve the boundary.
	add("author", story.ID, first.ID, "Nested response")
	own := add("reader", story.ID, story.ID, "My comment here")
	add("author", mine.ID, mine.ID, "Response to my story")
	add("author", story.ID, story.ID, "Latest top level")
	count, err := q.unreadReplies()
	must(t, err)
	if count != 2 || !strings.Contains(view("/"), "id=\"inbox\"") || !strings.Contains(view("/"), "class=\"unread\"") {
		t.Fatal("expected alerts for the two new top-level comments")
	}
	add("author", story.ID, own.ID, "Direct response to me")
	for _, path := range []string{subscribed, all} {
		body := view(path)
		if strings.Contains(body, "Earlier comment") || strings.Contains(body, "Nested response") ||
			strings.Count(body, "Another top level") != 1 || strings.Count(body, "Latest top level") != 1 ||
			strings.Index(body, "Latest top level") > strings.Index(body, "Another top level") {
			t.Fatalf("wrong subscribed comments on %s", path)
		}
		for _, text := range []string{"Direct response to me", "Response to my story", "My comment here"} {
			if strings.Contains(body, text) != (path == all) {
				t.Fatalf("wrong visibility of %q on %s", text, path)
			}
		}
	}
	if body := view("/replies?show=unread"); !strings.Contains(body, "Direct response to me") || !strings.Contains(body, "Latest top level") ||
		strings.Count(body, "data-unread=") != 3 || !strings.Contains(body, "data-mark-read") {
		t.Fatal("expected direct and subscribed replies in Unread")
	}
	_, err = s.run(moderate, "remove", now, "reader", first.ID, "")
	must(t, err)
	if strings.Contains(view(subscribed), "Another top level") {
		t.Fatal("hidden reply still listed")
	}
	must(t, action(story, "unsubscribe"))
	if count, err := q.unreadReplies(); err != nil || count != 1 {
		t.Fatal("unsubscribing should preserve only the direct reply alert")
	}
	if body := view(all); strings.Contains(body, "Latest top level") || !strings.Contains(body, "Direct response to me") {
		t.Fatal("unsubscribing removed the wrong replies")
	}
	must(t, action(story, "subscribe"))
	if strings.Contains(view(subscribed), "Latest top level") {
		t.Fatal("resubscribing replayed old replies")
	}
	q.Now += 15 * 86400
	must(t, action(story, "unsubscribe"))
	refused(t, action(story, "subscribe"))
	must(t, q.decide(pinForm("pin", "top", story.ID, 0)))
	must(t, action(story, "subscribe"))

	q.w = httptest.NewRecorder()
	must(t, q.exportAccount(url.Values{"key": {key}}))
	if !strings.Contains(q.w.(*httptest.ResponseRecorder).Body.String(), `"SubscribedStories":[1]`) {
		t.Fatal("account export omitted the subscribed story")
	}
	must(t, s.retireAccount(q.User, q.Now, ""))
	n, err := redis.Int(s.do("EXISTS", s.prefix+"subscriptions:reader"))
	must(t, err)
	if n != 0 {
		t.Fatal("retirement left private subscriptions behind")
	}
	refused(t, action(story, "subscribe"))
}

func TestStorySubscriptionLimit(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "reader")
	founder(t, s, "writer")
	subscribe := func(id int) error {
		_, err := s.run(storySubscription, "subscribe", now, "reader", id)
		return err
	}
	for i := 1; i <= storySubscriptionLimit+1; i++ {
		_, err := s.insert(&item{content: content{Title: "News"}}, "writer", "", "", now)
		must(t, err)
		if i <= storySubscriptionLimit {
			must(t, subscribe(i))
		}
	}
	refused(t, subscribe(storySubscriptionLimit+1))
	must(t, subscribe(1)) // Retrying at capacity must preserve the initial cutoff.
	key := s.prefix + "subscriptions:reader"
	n, err := redis.Int(s.do("ZCARD", key))
	must(t, err)
	seq, err := redis.Int(s.do("ZSCORE", key, 1))
	must(t, err)
	if n != storySubscriptionLimit || seq != 1 {
		t.Fatalf("got %d subscriptions, first cutoff %d", n, seq)
	}
	_, err = s.run(storySubscription, "unsubscribe", now, "reader", 1)
	must(t, err)
	must(t, subscribe(storySubscriptionLimit+1))
}

func TestStorySubscriptionScanBudget(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "reader")
	founder(t, s, "writer")
	q := authorRequest(t, s, "reader", now)
	_, err := s.insert(&item{content: content{Title: "Follow me"}}, "writer", "", "", now)
	must(t, err)
	_, err = s.run(storySubscription, "subscribe", now, "reader", 1)
	must(t, err)
	reply := func(author string) {
		_, err := s.insert(&item{Root: 1, Parent: 1, content: content{Text: "Reply"}}, author, "", "", now)
		must(t, err)
	}
	reply("writer")
	// The first unexamined entry is the only one the reader should see.
	for range replyScanBatches*(feedSize+1) - 1 {
		reply("reader")
	}
	for _, mode := range []string{"subscribed", "all"} {
		p := &page{request: q, Path: "/replies"}
		must(t, p.replies(1, url.Values{"show": {mode}}))
		if len(p.Items) != 0 || p.Next == "" {
			t.Fatal("an all-self page must stop scanning and offer a continuation")
		}
		next, err := url.Parse(p.Next)
		must(t, err)
		p = &page{request: q, Path: "/replies"}
		must(t, p.replies(1, next.Query()))
		if len(p.Items) != 1 || p.Items[0].ID != 2 || p.Next != "" {
			t.Fatal("lost the reply just beyond the scan budget")
		}
	}
}

func TestStorySubscriptionPages(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	key := founder(t, s, "reader")
	founder(t, s, "author")
	q := authorRequest(t, s, "reader", now)
	must(t, q.login("reader", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	for i := 1; i <= 34; i++ {
		_, err := s.insert(&item{content: content{Title: "Post " + num(int64(i))}}, "author", "", "", now)
		must(t, err)
		_, err = s.run(storySubscription, "subscribe", now, "reader", i)
		must(t, err)
	}
	for i := int64(1); i <= 34; i++ {
		_, err := s.insert(&item{Root: i, Parent: i, content: content{Text: "Reply " + num(i)}}, "author", "", "", now)
		must(t, err)
	}
	// The first raw page is entirely our own replies.
	for range feedSize + 1 {
		_, err := s.insert(&item{Root: 1, Parent: 1, content: content{Text: "Mine"}}, "reader", "", "", now)
		must(t, err)
	}
	_, err := s.run(moderate, "merge", now, "reader", 1, "", 2)
	must(t, err)
	_, err = s.run(mergeBatch, 1)
	must(t, err)
	_, err = s.run(moderate, "remove", now, "reader", 3, "")
	must(t, err)
	must(t, s.finishModeration())
	manage := "/replies?show=subscribed&manage=1"
	first := getPage(t, q.app, manage, 200, session).Body.String()
	if !strings.Contains(first, `href="/replies?manage=1&amp;page=2&amp;show=subscribed"`) {
		t.Fatal("management pager lost the subscription filters")
	}
	last := getPage(t, q.app, manage+"&page=2", 200, session).Body.String()
	if !strings.Contains(last, `Story #1 was merged. <a href="/item/2">`) || !strings.Contains(last, "Unavailable story #3") {
		t.Fatal("missing destination or leaked a removed story in subscription management")
	}
	for _, mode := range []string{"subscribed", "all"} {
		path := "/replies?show=" + mode
		var seen []int64
		for path != "" {
			p := &page{request: q, Path: "/replies"}
			p.r = httptest.NewRequest("GET", path, nil)
			must(t, p.replies(1, p.r.URL.Query()))
			for _, it := range p.Items {
				if it.Author != "author" || it.Root == 3 || (len(seen) > 0 && it.ID >= seen[len(seen)-1]) {
					t.Fatal("wrong reply order or merged/removed response")
				}
				seen = append(seen, it.ID)
			}
			path = p.Next
		}
		if len(seen) != 33 {
			t.Fatalf("%s returned %d replies", mode, len(seen))
		}
	}
	n, err := redis.Int(s.do("ZCARD", s.prefix+"responses:3"))
	must(t, err)
	if n != 0 {
		t.Fatal("removed story retained subscription responses")
	}
	// A subscription to the source alone must not opt the reader in to
	// the destination. A merge may even move the thread across communities.
	_, err = s.run(storySubscription, "unsubscribe", now, "reader", 2)
	must(t, err)
	_, err = s.insert(&item{Root: 2, Parent: 2, content: content{Text: "Destination only"}}, "author", "", "", now)
	must(t, err)
	if strings.Contains(getPage(t, q.app, "/replies?show=subscribed", 200, session).Body.String(), "Destination only") {
		t.Fatal("merged story subscribed the reader to a different discussion")
	}
}

func TestSubscriptionAlertMigrationAndBatches(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	founder(t, s, "reader")
	story := &item{content: content{Title: "Watched"}}
	_, err := s.insert(story, "writer", "", "", now)
	must(t, err)
	_, err = s.do("ZADD", s.prefix+"subscriptions:reader", 1, story.ID)
	must(t, err)
	add := func() int64 {
		c := &item{Root: story.ID, Parent: story.ID, content: content{Text: "A response"}}
		_, err := s.insert(c, "writer", "", "", now)
		must(t, err)
		return c.ID
	}
	add()
	must(t, s.upgrade(subscriptionUpgrade))
	q := authorRequest(t, s, "reader", now)
	for i := range 70 {
		name := "other" + num(int64(i))
		_, err = s.do("ZADD", s.prefix+"watchers:1", 0, name)
		must(t, err)
		_, err = s.do("ZADD", s.prefix+"subscriptions:"+name, 1, 1)
		must(t, err)
	}
	first := add()
	second := add()
	must(t, s.finishModeration())
	check := func(want int) {
		t.Helper()
		if got, err := q.unreadReplies(); err != nil || got != want {
			t.Fatalf("got %d alerts, want %d: %v", got, want, err)
		}
	}
	check(2)
	must(t, q.readReplies(url.Values{"id": {num(first)}}))
	check(1)
	for _, id := range []int64{first, second} {
		_, err = s.run(moderate, "remove", now, "writer", id, "")
		must(t, err)
	}
	must(t, s.finishModeration())
	check(0)
	for _, id := range []int64{first, second} {
		_, err = s.run(moderate, "unhide", now, "writer", id, story.ID, 1)
		must(t, err)
	}
	must(t, s.finishModeration())
	check(1)
	_, err = s.run(storySubscription, "unsubscribe", now, "reader", 1)
	must(t, err)
	check(0)

	// A hide saves outstanding receipts for a possible restore. Removing
	// the entire discussion must discard them for remaining subscribers.
	_, err = s.run(moderate, "remove", now, "writer", second, "")
	must(t, err)
	_, err = s.run(moderate, "remove", now, "writer", story.ID, "")
	must(t, err)
	must(t, s.finishModeration())
	must(t, s.finishModeration()) // Drain the subscription events queued by the purge.
	n, err := redis.Int(s.do("ZCARD", s.prefix+"notices:other0:"+num(story.ID)))
	must(t, err)
	if n != 0 {
		t.Fatal("removed discussion retained subscription receipts")
	}
}
