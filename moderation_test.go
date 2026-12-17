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
	_, err = s.run(moderate, "report", now, "writer", post.ID, 3, false)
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
	if !strings.Contains(view(post.Permalink(), 200), "Flagged text") {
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
	// A pending vote will be refunded. The voter and guests should see
	// the same settled score on the placeholder, without an undo action.
	hidden, err := s.get(parent.ID, "reader")
	must(t, err)
	if hidden.Score != 0 || hidden.Vote != "" || hidden.Undo {
		t.Error("moderated comment still includes a provisional vote")
	}
	_, branch, found := strings.Cut(view(post.Permalink(), 200), `<article class="comment" id="c2">`)
	row, _, replies := strings.Cut(branch, `<div class="branch">`)
	if !found || !replies || strings.Count(row, " disabled") != 2 {
		t.Fatal("expected a moderated parent with disabled voting")
	}
	for _, want := range []string{`src="/static/deleted.svg"`, "moderated comment", "<b>0</b>",
		`<em>this comment was hidden by a moderator</em>`, `href="#c2"`, `class="fold link"`} {
		if !strings.Contains(row, want) {
			t.Errorf("moderated parent missing %q", want)
		}
	}
	for _, gone := range []string{"writer", "mod-badge", "comment-controls", "<form", "deleted comment"} {
		if strings.Contains(row, gone) {
			t.Errorf("unexpected %q in moderated parent", gone)
		}
	}
	if !strings.Contains(view(post.Permalink()+"?show=new", 200), `href="/item/1/needle#c2">↳ moderated comment</a>`) {
		t.Error("missing link to moderated parent in Newest")
	}
	for _, path := range []string{post.Permalink(), post.Permalink() + "?show=new", "/comments", "/u/writer"} {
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
	_, err = s.run(moderate, "report", now, "user1", post.ID, 1, false, "spam", 0)
	must(t, err)
	queue(1)
	must(t, remove(post.ID))
	queue(0)
	_, err = s.run(moderate, "report", now, "user2", post.ID, 1, false, "spam", 0)
	refused(t, err)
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
	for _, path := range []string{"/item/2", "/item/2/old_title"} {
		w := getPage(t, a, path+"?focus=133", 303, nil)
		if w.Header().Get("Location") != "/item/1?focus=133" {
			t.Fatal("merged permalink lost its comment")
		}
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
	checkCounts := func(name string, stories, comments int64) {
		t.Helper()
		u, err := s.lookup(name)
		must(t, err)
		if u.Stories != stories || u.Comments() != comments {
			t.Fatalf("%s has %d stories and %d comments, want %d and %d", name, u.Stories, u.Comments(), stories, comments)
		}
	}
	checkCounts("editor", 1, 1)
	checkCounts("reader", 0, 130) // Merging removed the duplicate story only.
	// Rebuild the same counts from pre-upgrade data, resuming in the
	// middle of a member's history and repeating on the next startup.
	_, err = s.do("HDEL", s.prefix+"u:editor", "stories")
	must(t, err)
	cursor, err := s.run(profileCounts)
	must(t, err)
	if cursor == "done" {
		t.Fatal("expected a bounded profile count batch")
	}
	must(t, s.upgrade(profileCounts))
	must(t, s.upgrade(profileCounts))
	checkCounts("editor", 1, 1)
	checkCounts("reader", 0, 130)
	// A deleted parent keeps its position and its children's inbox links.
	// Simulate a crash after the commit and before the remote body purge.
	_, err = s.run(moderate, "delete", now, "editor", first.ID, "", 0)
	must(t, err)
	must(t, s.finishModeration())
	checkBodyGone(t, s, first)
	unread(130)
	checkCounts("editor", 1, 0)
	_, err = s.run(moderate, "remove", now, "editor", target.ID, "")
	must(t, err)
	must(t, s.finishModeration())
	unread(3) // The first batch includes the parent and 127 direct replies.
	must(t, s.finishModeration())
	unread(0)
	checkCounts("editor", 0, 0)
	checkCounts("reader", 0, 0)
	// A rebuild must ignore the replies to the removed story even when
	// their IDs still belong to the author's history.
	_, err = s.do("DEL", s.prefix+"upgrade:profile-counts")
	must(t, err)
	must(t, s.upgrade(profileCounts))
	checkCounts("reader", 0, 0)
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
	q := &request{app: a, Now: now, r: httptest.NewRequest("GET", root.Permalink(), nil), User: member}
	render := func() string {
		t.Helper()
		w := httptest.NewRecorder()
		q.w = w
		must(t, q.read(root.Permalink()))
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
	must(t, q.post("/comment", url.Values{"byline": {"named"}, "root": {"1"}, "parent": {"1"}, "text": {"Hello"}}))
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
	if strings.Count(page, "<details data-hint") != 2 || strings.Count(page, "<summary>Formatting help</summary>") != 2 {
		t.Fatal("the top-level composer and reply form each need collapsible formatting help")
	}
	// Live balance updates replace the numeric text. Keep the currency
	// outside that node and include it in the accessible reply price.
	if !strings.Contains(page, `data-balance>`+num(q.User.Balance)+`</span> <img class="coin"`) ||
		!strings.Contains(page, `Reply for 1</span> <img class="coin"`) ||
		strings.Count(page, `Comment for 1</span> <img class="coin"`) != 2 ||
		strings.Count(page, `Comment anonymously for 12</span> <img class="coin"`) != 2 ||
		!strings.Contains(page, `Send report for 1 <img class="coin"`) {
		t.Fatal("balance or reply price missing its streetcred icon")
	}
	controls := page[first:]
	reply := strings.Index(controls, `Reply for 1`)
	save := strings.Index(controls, `class="bookmark`)
	share := strings.Index(controls, `class="share"`)
	if reply < 0 || save <= reply || share <= save {
		t.Fatal("expected Reply, Save and Share in that order")
	}
	if !strings.Contains(page, `<span class="close-reply">Close editor</span></summary>`) {
		t.Fatal("reply toggle missing its close label")
	}
	for _, text := range []string{"Hello", "mod-link", `class="reaction-picker"`, `value="love"`, `value="fun"`, `value="insightful"`, `value="thanks"`, `value="wtf"`, `value="sad"`} {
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

func TestStoryReports(t *testing.T) {
	s, now, key := moderatorFixture(t)
	story := &item{Sub: "music", content: content{Title: "Live session", URL: "https://example.org/song"}}
	_, err := s.insert(story, "operator", "", "", now)
	must(t, err)
	id := num(story.ID)
	reader := authorRequest(t, s, "elena", now)
	f := url.Values{"id": {id}, "action": {"report"}, "next": {"/s/music"}}
	must(t, reader.vote(f))
	html := reader.w.(*httptest.ResponseRecorder).Body.String()
	for _, want := range []string{"Report story", story.Title, "example.org", "Cancel", "Choose a reason"} {
		if !strings.Contains(html, want) {
			t.Fatalf("story confirmation missing %q", want)
		}
	}
	f.Set("confirm", "report")
	f.Set("reason", "scam")
	f.Set("cost", "1")
	f.Set("version", "0")
	_, err = s.run(moderate, "edit", now, "operator", story.ID, "", 0, "New title", "title")
	must(t, err)
	refused(t, reader.vote(f)) // The story changed while the dialog was open.
	balance(t, s, "elena", 42)
	f.Set("version", "1")
	must(t, reader.vote(f))
	must(t, reader.vote(f))
	balance(t, s, "elena", 41)

	_, err = s.do("HSET", s.prefix+"u:david", "mod:music", 1)
	must(t, err)
	mod := authorRequest(t, s, "david", now)
	must(t, mod.login("david", key))
	session := mod.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	view := func(path string) string { return getPage(t, mod.app, path, 200, session).Body.String() }
	for _, name := range []string{"alice", "bruno"} {
		if strings.Contains(view("/review?sub=music"), "New title") {
			t.Fatal("story queued before three distinct reports")
		}
		_, err = s.run(moderate, "report", now, name, story.ID, 3, false, "spam", 1)
		must(t, err)
	}
	queue := view("/review?sub=music")
	for _, want := range []string{"1 item to check", "New title", "3 reports", "Spam or advertising × 2", "Scam or phishing × 1", "Moderate story", `value="keep"`} {
		if !strings.Contains(queue, want) {
			t.Fatalf("review queue missing %q", want)
		}
	}
	if strings.Contains(queue, "elena") || !strings.Contains(view("/review?id="+id), "Scam or phishing × 1") {
		t.Fatal("moderators should see reason counts without reporter identities")
	}
	refused(t, reader.decide(url.Values{"decision": {"keep"}, "id": {id}}))
	must(t, mod.decide(url.Values{"decision": {"keep"}, "id": {id}}))
	if !strings.Contains(view("/review?sub=music"), "No items to check") {
		t.Fatal("kept story still queued")
	}
	must(t, reader.vote(f)) // Keep must not let an earlier reporter pay again.
	balance(t, s, "elena", 41)
	got, err := s.get(story.ID, "elena")
	must(t, err)
	if got.Status != "live" || got.Score != 0 || got.Reports != 0 || !got.Reported {
		t.Fatal("Keep changed visibility, score or report state")
	}
	log := getPage(t, mod.app, "/modlog?sub=music", 200, nil).Body.String()
	if !strings.Contains(log, `kept <a href="/item/`+id+`">story #`+id+`</a> visible`) ||
		strings.Contains(log, "elena") || strings.Contains(log, "phishing") {
		t.Fatal("public story decision incorrect or exposed report details")
	}
}

func reactionFixture(t *testing.T, others ...string) (*request, *item, *item) {
	t.Helper()
	s := testStore(t)
	now := time.Now().Unix()
	for _, name := range append([]string{"writer", "reader"}, others...) {
		founder(t, s, name)
	}
	story := &item{content: content{Title: "Reactions"}}
	_, err := s.insert(story, "writer", "", "", now)
	must(t, err)
	comment := &item{Root: story.ID, Parent: story.ID, content: content{Text: "Hello"}}
	_, err = s.insert(comment, "writer", "", "", now)
	must(t, err)
	return authorRequest(t, s, "reader", now), story, comment
}

func TestVisibleReactionCounts(t *testing.T) {
	q, story, comment := reactionFixture(t, "first", "second", "third", "fourth")
	view := func(user string) string {
		t.Helper()
		q.User = nil
		if user != "" {
			var err error
			q.User, err = q.lookup(user)
			must(t, err)
		}
		w := httptest.NewRecorder()
		q.w = w
		q.r = httptest.NewRequest("GET", story.Permalink(), nil)
		must(t, q.read(story.Permalink()))
		return w.Body.String()
	}
	if strings.Contains(view("reader"), "reaction-counts") {
		t.Fatal("empty reactions row")
	}
	for user, op := range map[string]string{"first": "love", "second": "love", "third": "insightful", "fourth": "sad"} {
		_, err := q.run(votes, op, q.Now, user, comment.ID)
		must(t, err)
	}
	for _, user := range []string{"", "writer", "reader", "first"} {
		html := view(user)
		visible, _, picker := strings.Cut(html, `<details class="reaction-picker"`)
		if picker != (user == "reader" || user == "first") {
			t.Fatalf("wrong picker permissions for %q", user)
		}
		for _, op := range []string{"love", "insightful", "sad"} {
			pressed := user == "first" && op == "love"
			button := fmt.Sprintf(`<button name="action" value="%s" aria-pressed="%t"`, op, pressed)
			if strings.Contains(visible, button) != picker {
				t.Fatalf("wrong permissions for the %s count for %q", op, user)
			}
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
	if html := view("reader"); strings.Contains(html, "reaction-picker") || strings.Contains(html, `value="love"`) ||
		!strings.Contains(html, `aria-label="Love, 2"`) {
		t.Fatal("closed voting should keep the counts read-only")
	}
}

func TestInlineReactionCounts(t *testing.T) {
	q, story, comment := reactionFixture(t, "other")
	_, err := q.run(votes, "love", q.Now, "other", comment.ID)
	must(t, err)
	q.r = httptest.NewRequest("POST", "/vote", nil)
	q.r.Header.Set("X-Fragment", "vote")
	formID := "reactions-" + num(comment.ID)
	for _, step := range []struct {
		action, love, selected string
	}{
		{"save", "Love, 1", ""},
		{"love", "Love, 2, including yours", "love"},
		{"sad", "Love, 1", "sad"},
		{"sad", "Love, 1", ""},
	} {
		w := httptest.NewRecorder()
		q.w = w
		must(t, q.vote(url.Values{"id": {num(comment.ID)}, "action": {step.action}, "next": {story.Permalink()}}))
		_, actions, ok := strings.Cut(w.Body.String(), `<div class="actions"><form method="post" action="/vote" data-inline id="`+formID+`">`)
		if !ok {
			t.Fatalf("missing inline vote form %q after %s", formID, step.action)
		}
		counts, picker, ok := strings.Cut(actions, `<details class="reaction-picker"`)
		if !ok || !strings.Contains(counts, `aria-label="`+step.love+`"`) ||
			strings.Contains(counts, `value="sad"`) != (step.selected == "sad") {
			t.Fatalf("wrong counts after %s: %s", step.action, counts)
		}
		// Older tabs move the counts outside the form when applying a vote response.
		if buttons := strings.Count(counts, `<button `); buttons == 0 || strings.Count(counts, ` form="`+formID+`"`) != buttons {
			t.Fatalf("unbound reaction count after %s: %s", step.action, counts)
		}
		for _, op := range []string{"love", "sad"} {
			pressed := `value="` + op + `" aria-pressed="true"`
			want := op == step.selected
			if strings.Contains(counts, pressed) != want || strings.Contains(picker, pressed) != want {
				t.Fatalf("wrong %s selection after %s", op, step.action)
			}
		}
	}
}
