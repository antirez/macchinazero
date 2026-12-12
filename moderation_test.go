package main

import (
	"fmt"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func TestReportsAndRemoval(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	for _, name := range []string{"editor", "writer", "reader"} {
		founder(t, s, name)
	}
	for i := 1; i <= 6; i++ {
		_, err := s.run(accounts, "register", now, "user"+num(int64(i)), digest(token()), token(), num(int64(i)), num(int64(i)), 96)
		must(t, err)
	}
	a, err := newApp(s, "https://example.test")
	must(t, err)
	editor, err := s.lookup("editor")
	must(t, err)
	mod := &request{app: a, User: editor, Now: now, w: httptest.NewRecorder(),
		r: httptest.NewRequest("POST", "/review", nil)}
	post := &item{content: content{Title: "Needle", Text: "Private after removal"}}
	_, err = s.insert(post, "writer", "", "", now)
	must(t, err)
	parent := &item{Root: post.ID, Parent: post.ID, content: content{Text: "Flagged text"}}
	_, err = s.insert(parent, "writer", "", "", now)
	must(t, err)
	child := &item{Root: post.ID, Parent: parent.ID, content: content{Text: "Visible child"}}
	_, err = s.insert(child, "reader", "", "", now)
	must(t, err)
	_, err = s.run(votes, "save", now, "editor", child.ID)
	must(t, err)
	_, err = s.run(votes, "up", now, "reader", parent.ID)
	must(t, err)
	_, err = s.run(moderate, "report", now, "user1", post.ID, 3, false)
	refused(t, err)
	_, err = s.run(moderate, "remove", now, "user1", parent.ID, "")
	refused(t, err)

	queue := func(want int) {
		t.Helper()
		n, err := redis.Int(s.do("ZCARD", s.prefix+"check"))
		must(t, err)
		if n != want {
			t.Fatalf("got %d comments to check, want %d", n, want)
		}
	}
	report := func(names ...string) {
		t.Helper()
		for _, name := range names {
			_, err := s.run(moderate, "report", now, name, parent.ID, 3, false)
			must(t, err)
		}
	}
	report("user1", "user1", "user2")
	queue(0)
	report("user3")
	queue(1)
	got, err := s.get(parent.ID, "user1")
	must(t, err)
	if got.Status != "live" || !got.Reported || got.Reports != 3 || got.Score != 0 {
		t.Fatal("reporting changed visibility or counted a duplicate")
	}
	balance(t, s, "user1", 41)
	_, err = s.run(moderate, "keep", now, "editor", parent.ID)
	must(t, err)
	report("user1", "user4", "user5")
	queue(0)
	report("user6")
	queue(1)

	// Warm another worker's guest cache before hiding the parent.
	other, err := newApp(s, a.origin)
	must(t, err)
	view := func(path string, code int) string {
		t.Helper()
		w := httptest.NewRecorder()
		other.ServeHTTP(w, httptest.NewRequest("GET", a.origin+path, nil))
		if w.Code != code {
			t.Fatalf("%s: got %d, want %d", path, w.Code, code)
		}
		return w.Body.String()
	}
	if !strings.Contains(view("/item/1", 200), "Flagged text") {
		t.Fatal("comment unexpectedly hidden")
	}
	view("/", 200)
	view("/comments", 200)
	remove := func(id int64) error {
		mod.w = httptest.NewRecorder()
		return mod.decide(url.Values{"decision": {"remove"}, "id": {num(id)}})
	}
	must(t, remove(parent.ID))
	refused(t, remove(parent.ID))
	queue(0)
	for _, path := range []string{"/item/1", "/item/1?show=new", "/comments", "/u/writer"} {
		page := view(path, 200)
		if strings.Contains(page, "Flagged text") || (path != "/u/writer" && !strings.Contains(page, "Visible child")) {
			t.Fatal("hidden parent leaked or replies lost", path)
		}
	}
	_, err = s.run(votes, "settle", now+65)
	must(t, err)
	balance(t, s, "reader", 4095)
	writer, err := s.lookup("writer")
	must(t, err)
	if writer.Accepted != 1 {
		t.Fatal("removal should decrement the published count once")
	}
	must(t, remove(post.ID))
	view("/item/1", 404)
	for _, path := range []string{"/", "/new", "/comments", "/search?q=needle", "/u/reader", "/u/writer"} {
		page := view(path, 200)
		if strings.Contains(page, "Needle") || strings.Contains(page, "Visible child") {
			t.Fatal("removed discussion leaked", path)
		}
	}
	mod.w = httptest.NewRecorder()
	must(t, mod.read("/saved"))
	if strings.Contains(mod.w.(*httptest.ResponseRecorder).Body.String(), "Visible child") {
		t.Fatal("removed discussion leaked via saved items")
	}
	d, key, slot := s.location(post)
	c := d.pool.Get()
	defer c.Close()
	if _, err := redis.Bytes(c.Do(d.get, key, slot)); err != redis.ErrNil {
		t.Fatalf("removed story body still present: %v", err)
	}
	_, err = s.run(votes, "up", now, "editor", child.ID)
	refused(t, err)
	_, err = s.insert(&item{Root: post.ID, Parent: child.ID}, "editor", "", "", now)
	refused(t, err)
}

func TestMergeAcrossShards(t *testing.T) {
	s, err := openStore("range:", testRedis(t), "2="+testRedis(t))
	must(t, err)
	t.Cleanup(s.close)
	now := time.Now().Unix()
	founder(t, s, "editor")
	founder(t, s, "reader")
	create := func(who, text string, root, parent int64) *item {
		t.Helper()
		it := &item{Root: root, Parent: parent, content: content{Text: text}}
		_, err := s.insert(it, who, "", "", now)
		must(t, err)
		return it
	}
	target := create("editor", "canonical", 0, 0)
	source := create("reader", "duplicate", 0, 0)
	first := create("editor", "first", source.ID, source.ID)
	for i := 0; i < 130; i++ {
		create("reader", fmt.Sprint(i), source.ID, first.ID)
	}
	_, err = s.run(votes, "up", now, "reader", first.ID)
	must(t, err)
	_, err = s.run(moderate, "merge", now, "editor", source.ID, "", source.ID)
	refused(t, err)
	_, err = s.run(moderate, "merge", now, "editor", source.ID, "", target.ID)
	must(t, err)
	state, err := s.run(mergeBatch, source.ID)
	must(t, err)
	if state != "more" {
		t.Fatal("long thread must yield between batches")
	}
	_, err = s.run(moderate, "remove", now, "editor", target.ID, "")
	refused(t, err)
	must(t, s.finishModeration())
	must(t, s.finishModeration())
	root, err := s.get(target.ID, "")
	must(t, err)
	top, err := s.get(first.ID, "reader")
	must(t, err)
	last, err := s.get(first.ID+130, "")
	must(t, err)
	if root.Count != 131 || root.Text != "canonical" || top.Parent != target.ID || top.Vote != "up" ||
		top.Score != 1 || top.Text != "first" || last.Text != "129" || last.Root != target.ID ||
		last.Parent != first.ID || last.Time != now || last.Seq != first.ID+130 {
		t.Fatal("merge changed reply structure, chronology, content or votes")
	}
	a, err := newApp(s, "https://example.test")
	must(t, err)
	w := httptest.NewRecorder()
	a.ServeHTTP(w, httptest.NewRequest("GET", a.origin+"/item/2?focus=133", nil))
	if w.Code != 303 || w.Header().Get("Location") != "/item/1?focus=133" {
		t.Fatal("merged permalink lost its comment")
	}
	unread := func(want int) {
		t.Helper()
		n, err := redis.Int(s.do("ZCARD", s.prefix+"alerts:editor"))
		must(t, err)
		if n != want {
			t.Fatalf("got %d unread replies, want %d", n, want)
		}
	}
	unread(130)
	// A deleted parent keeps its position and its children's inbox links.
	// Simulate a crash after the commit and before the remote body purge.
	_, err = s.run(moderate, "delete", now, "editor", first.ID, "", 0)
	must(t, err)
	must(t, s.finishModeration())
	checkBodyGone(t, s, first)
	unread(130)
	_, err = s.run(moderate, "remove", now, "editor", target.ID, "")
	must(t, err)
	must(t, s.finishModeration())
	unread(3) // The first batch includes the parent and 127 direct replies.
	must(t, s.finishModeration())
	unread(0)
}

func TestComposerAndModeratorControls(t *testing.T) {
	s := testStore(t)
	endWelcomeGifts(t, s)
	now := time.Now().Unix()
	founder(t, s, "editor")
	_, err := s.run(accounts, "register", now, "newcomer", digest(token()), token(), "network", "network", 96)
	must(t, err)
	root := &item{content: content{Title: "Open thread"}}
	_, err = s.insert(root, "editor", "", "", now)
	must(t, err)
	a, err := newApp(s, "https://example.test")
	must(t, err)
	member, err := s.lookup("newcomer")
	must(t, err)
	q := &request{app: a, Now: now, r: httptest.NewRequest("GET", root.Link(), nil), User: member}
	render := func() string {
		t.Helper()
		w := httptest.NewRecorder()
		q.w = w
		must(t, q.read(root.Link()))
		return w.Body.String()
	}
	locked := render()
	if !strings.Contains(locked, "required disabled") || !strings.Contains(locked, "You need 1 streetcred") ||
		strings.Contains(locked, "mod-link") || strings.Contains(locked, "reaction-picker") {
		t.Fatal("wrong controls for a new reader")
	}
	refused(t, q.decide(url.Values{"decision": {"remove"}, "id": {num(root.ID)}}))
	_, err = s.run(accounts, "send", now, "editor", "newcomer", 2, token())
	must(t, err)
	q.User, err = s.lookup("newcomer")
	must(t, err)
	unlocked := render()
	if strings.Contains(unlocked, "required disabled") || !strings.Contains(unlocked, "data-composer") ||
		strings.Contains(unlocked, "<details class=\"composer\"") {
		t.Fatal("top-level composer is closed or disabled")
	}
	must(t, q.comment(url.Values{"root": {"1"}, "parent": {"1"}, "text": {"Hello"}}))
	balance(t, s, "newcomer", 0)
	q.User, err = s.lookup("editor")
	must(t, err)
	page := render()
	tabs := strings.Index(page, "data-thread=")
	form := strings.Index(page, "data-composer")
	first := strings.Index(page, `<article class="comment"`)
	if tabs < 0 || form <= tabs || first <= form {
		t.Fatal("expected discussion tabs, top-level composer, then the first comment")
	}
	// Live balance updates replace the numeric text. Keep the currency
	// outside that node and include it in the accessible reply price.
	if !strings.Contains(page, `data-balance>`+num(q.User.Balance)+`</span> <img class="coin"`) ||
		!strings.Contains(page, `Reply for 1</span> <img class="coin"`) ||
		strings.Count(page, `Post comment for 1</span> <img class="coin"`) != 2 || !strings.Contains(page, `Send report for 1 <img class="coin"`) {
		t.Fatal("balance or reply price missing its streetcred icon")
	}
	for _, text := range []string{"Hello", "mod-link", `class="reaction-picker"`, `value="love"`, `value="fun"`, `value="insightful"`, `value="wtf"`, `value="sad"`} {
		if !strings.Contains(page, text) {
			t.Errorf("missing %s", text)
		}
	}
	// A stale session must not retain moderation rights after revocation.
	_, err = s.do("HDEL", s.prefix+"u:editor", "mod")
	must(t, err)
	refused(t, q.decide(url.Values{"decision": {"remove"}, "id": {"1"}}))
	got, err := s.get(1, "")
	must(t, err)
	if got.Title != root.Title {
		t.Fatal("revoked moderator removed the story")
	}
}

func TestReportConfirmation(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "alice")
	founder(t, s, "bob")
	_, err := s.insert(&item{content: content{Title: "Story"}}, "alice", "", "", now)
	must(t, err)
	_, err = s.insert(&item{Root: 1, Parent: 1, content: content{Text: "Original"}}, "alice", "", "", now)
	must(t, err)
	q := authorRequest(t, s, "bob", now)
	q.Reports = 1
	f := url.Values{"action": {"report"}, "id": {"2"}, "next": {"/item/1"}}
	must(t, q.vote(f))
	html := q.w.(*httptest.ResponseRecorder).Body.String()
	if !strings.Contains(html, "Cancel") || !strings.Contains(html, "Send report") || !strings.Contains(html, "Choose a reason") {
		t.Fatal("missing non-JavaScript confirmation")
	}
	f.Set("confirm", "report")
	f.Set("reason", "spam")
	f.Set("version", "0")
	must(t, q.vote(f)) // An old, unpriced form must show the new confirmation.
	balance(t, s, "bob", 4096)
	f.Set("cost", "1")
	f.Set("reason", "invented")
	refused(t, q.vote(f))
	f.Set("reason", "spam")
	f.Set("version", "0")
	_, err = s.run(moderate, "edit", now, "alice", 2, "", 0, "Replacement", "")
	must(t, err)
	refused(t, q.vote(f))
	it, err := s.get(2, "bob")
	must(t, err)
	if it.Reports != 0 || it.Reported {
		t.Fatal("report recorded without valid confirmation")
	}
	f.Set("version", "1")
	balance(t, s, "bob", 4096)
	_, err = s.do("HSET", s.prefix+"u:bob", "balance", 0)
	must(t, err)
	refused(t, q.vote(f))
	balance(t, s, "bob", 0)
	_, err = s.do("HSET", s.prefix+"u:bob", "balance", 4096)
	must(t, err)
	daily := s.prefix + "report-limit:bob:" + num(now/86400)
	_, err = s.do("SET", daily, 10)
	must(t, err)
	refused(t, q.vote(f))
	balance(t, s, "bob", 4096)
	_, err = s.do("DEL", daily)
	must(t, err)
	must(t, q.vote(f))
	f.Set("reason", "other")
	must(t, q.vote(f))
	balance(t, s, "bob", 4095)
	q.w = httptest.NewRecorder()
	q.r = httptest.NewRequest("GET", "/review", nil)
	must(t, q.read("/review"))
	html = q.w.(*httptest.ResponseRecorder).Body.String()
	if !strings.Contains(html, "Spam or advertising × 1") || strings.Contains(html, "Other ×") {
		t.Fatal("incorrect or duplicated reason counts")
	}
	_, err = s.run(moderate, "keep", now, "alice", 2, "")
	must(t, err)
	exists, err := redis.Bool(s.do("EXISTS", s.prefix+"reasons:2"))
	must(t, err)
	if exists {
		t.Fatal("decision retained stale reasons")
	}
}

func TestVisibleReactionCounts(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	for _, name := range []string{"writer", "reader", "first", "second", "third", "fourth"} {
		founder(t, s, name)
	}
	story := &item{content: content{Title: "Reactions"}}
	_, err := s.insert(story, "writer", "", "", now)
	must(t, err)
	comment := &item{Root: story.ID, Parent: story.ID, content: content{Text: "Hello"}}
	_, err = s.insert(comment, "writer", "", "", now)
	must(t, err)
	q := authorRequest(t, s, "reader", now)
	view := func(user string) string {
		t.Helper()
		q.User = nil
		if user != "" {
			q.User, err = s.lookup(user)
			must(t, err)
		}
		w := httptest.NewRecorder()
		q.w = w
		q.r = httptest.NewRequest("GET", story.Link(), nil)
		must(t, q.read(story.Link()))
		return w.Body.String()
	}
	if strings.Contains(view("reader"), "reaction-counts") {
		t.Fatal("empty reactions row")
	}
	for user, op := range map[string]string{"first": "love", "second": "love", "third": "insightful", "fourth": "sad"} {
		_, err = s.run(votes, op, now, user, comment.ID)
		must(t, err)
	}
	for _, user := range []string{"", "writer", "reader", "first"} {
		html := view(user)
		visible, _, picker := strings.Cut(html, `<details class="reaction-picker"`)
		if picker != (user == "reader" || user == "first") {
			t.Fatalf("wrong picker permissions for %q", user)
		}
		if strings.Count(visible, `class="reaction-counts"`) != 1 ||
			!strings.Contains(visible, `aria-label="Love, 2`) || !strings.Contains(visible, `aria-label="Insightful, 1"`) ||
			!strings.Contains(visible, `aria-label="Sad, 1"`) || !strings.Contains(visible, `#sad"`) ||
			strings.Contains(visible, `#fun"`) || strings.Contains(visible, `#wtf"`) ||
			strings.Contains(visible, `class="mine"`) != (user == "first") {
			t.Fatalf("incorrect reactions outside the picker for %q", user)
		}
	}
	q.Now += 14 * 86400
	if html := view("reader"); strings.Contains(html, "reaction-picker") || !strings.Contains(html, `aria-label="Love, 2"`) {
		t.Fatal("closed voting should keep the counts")
	}
}
