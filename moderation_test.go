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
	for _, path := range []string{post.Permalink(), post.Permalink() + "?show=new", "/comments", "/u/writer", "/u/writer?show=comments"} {
		page := view(path, 200)
		if strings.Contains(page, "Flagged text") || (!strings.HasPrefix(path, "/u/") && !strings.Contains(page, "Visible child")) {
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
	for _, path := range []string{
		"/", "/new", "/comments", "/search?q=needle",
		"/u/reader", "/u/reader?show=comments", "/u/writer", "/u/writer?show=stories",
	} {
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

func TestRefundedVoteOnRestoredComment(t *testing.T) {
	for _, action := range []string{"unhide", "merge"} {
		t.Run(action, func(t *testing.T) {
			s := testStore(t)
			now := time.Now().Unix()
			for _, name := range []string{"editor", "writer", "reader", "other"} {
				founder(t, s, name)
			}
			run := func(sc *redis.Script, args ...any) {
				t.Helper()
				_, err := s.run(sc, args...)
				must(t, err)
			}
			story := &item{content: content{Title: "Original"}}
			_, err := s.insert(story, "editor", "", "", now)
			must(t, err)
			reply := &item{Root: story.ID, Parent: story.ID, content: content{Text: "Reply"}}
			_, err = s.insert(reply, "writer", "", "", now)
			must(t, err)
			// A different reader's settled vote must survive the refund.
			run(votes, "down", now, "editor", reply.ID, 2)
			run(votes, "settle", now+60)
			run(votes, "up", now+61, "reader", reply.ID)
			run(votes, "down", now+61, "other", reply.ID, 2)
			balance(t, s, "reader", 4094)
			root := story.ID
			if action == "unhide" {
				run(moderate, "remove", now+62, "editor", reply.ID)
			} else {
				target := &item{content: content{Title: "Destination"}}
				_, err = s.insert(target, "editor", "", "", now+62)
				must(t, err)
				root = target.ID
				run(moderate, "merge", now+62, "editor", story.ID, "", root)
			}
			// Settlement can run while hidden or before the reply's merge batch.
			run(votes, "settle", now+121)
			balance(t, s, "reader", 4096)
			balance(t, s, "other", 4096)
			balance(t, s, "writer", 4095)
			if action == "unhide" {
				run(moderate, "unhide", now+122, "editor", reply.ID, root, 1)
			} else {
				run(mergeBatch, story.ID)
			}
			check := func(viewer, vote string, score int) {
				t.Helper()
				got, err := s.get(reply.ID, viewer)
				must(t, err)
				if got.Status != "live" || got.Root != root || got.Score != score || got.Vote != vote || got.Undo {
					t.Fatalf("viewer %q: status %s, root %d, score %d, vote %q, undo %t", viewer, got.Status, got.Root, got.Score, got.Vote, got.Undo)
				}
			}
			check("reader", "", -1)
			check("other", "", -1)
			check("editor", "down", -1)
			run(votes, "up", now+123, "reader", reply.ID)
			run(votes, "settle", now+183)
			check("reader", "up", 0)
			check("", "", 0)
			balance(t, s, "reader", 4094)
			balance(t, s, "writer", 4096)
		})
	}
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
		for prefix, want := range map[string]int64{"by-stories:": stories, "by-comments:": comments} {
			got, err := redis.Int64(s.do("ZCARD", s.prefix+prefix+name))
			must(t, err)
			if got != want {
				t.Fatalf("%s%s has %d entries, want %d", prefix, name, got, want)
			}
		}
	}
	checkCounts("editor", 1, 1)
	checkCounts("reader", 0, 130) // Merging removed the duplicate story only.
	// Rebuild the same counts from pre-upgrade data, resuming in the
	// middle of a member's history and repeating on the next startup.
	_, err = s.do("SET", s.prefix+"upgrade:profile-counts", "done")
	must(t, err)
	_, err = s.do("DEL", s.prefix+"by-stories:editor", s.prefix+"by-comments:editor", s.prefix+"by-comments:reader")
	must(t, err)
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
	_, err = s.do("DEL", s.prefix+"upgrade:profile-feeds")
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
	must(t, q.post("/comment", url.Values{"byline": {"named"}, "comment_policy": {"1"}, "root": {"1"}, "parent": {"1"}, "text": {"Hello"}}))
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
	if strings.Count(page, `name="comment_policy" value="1"`) != 2 || strings.Count(page, `href="/privacy#comments"`) != 2 {
		t.Fatal("both the top-level and inline composer must show the current retention notice")
	}
	if strings.Count(page, "<details data-hint") != 2 || strings.Count(page, "<summary>Formatting help</summary>") != 2 {
		t.Fatal("the top-level composer and reply form each need collapsible formatting help")
	}
	if strings.Count(page, `placeholder="Please use AI only for minor grammar corrections."></textarea>`) != 2 {
		t.Fatal("expected the writing hint in both empty comment boxes")
	}
	// Prices belong on the submission buttons, not the editor toggle.
	if !strings.Contains(page, `data-balance>`+num(q.User.Balance)+`</span> <img class="coin"`) ||
		strings.Count(page, `Comment</span> <span class="price">1</span> <img class="coin"`) != 2 ||
		strings.Count(page, `Comment anonymously</span> <span class="price">12</span> <img class="coin"`) != 2 ||
		!strings.Contains(page, `<button value="report" class="priced" disabled>Send report</button>`) ||
		!strings.Contains(page, "is free to report") || !strings.Contains(page, "Other reports cost 1 streetcred") {
		t.Fatal("balance or reply price missing its streetcred icon")
	}
	controls := page[first:]
	reply := strings.Index(controls, string(icon("bubble"))+`<span>Reply</span>`)
	react := strings.Index(controls, `class="reaction-picker"`)
	save := strings.Index(controls, `data-tip="Save"`)
	share := strings.Index(controls, `data-tip="Share"`)
	report := strings.Index(controls, `value="report"`)
	if react < 0 || save <= react || share <= save || report <= share || reply <= report {
		t.Fatal("expected React, Save, Share, Report and Reply in that order")
	}
	if !strings.Contains(controls[report:], `aria-haspopup="dialog">Report</button>`) {
		t.Fatal("expected a text-only Report button")
	}
	cancel := strings.Index(controls, `<button type="button" class="cancel-reply" hidden>Cancel</button>`)
	if strings.Count(page, `class="cancel-reply"`) != 1 || cancel <= strings.Index(controls, `value="anonymous"`) || cancel <= reply {
		t.Fatal("expected a non-submitting Cancel button after the reply submission buttons only")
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
	for _, want := range []string{"1 item to check", "New title", "3 reports", "Spam or advertising × 2", "Scam or phishing × 1", `href="/review?id=` + id + `">Moderate</a>`, `value="keep"`} {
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
		q.r = httptest.NewRequest("GET", story.Permalink(), nil)
		must(t, q.read(story.Permalink()))
		return w.Body.String()
	}
	empty := view("reader")
	if strings.Contains(empty, "reaction-counts") ||
		!strings.Contains(empty, `<summary aria-label="React">`+string(icon("react"))+` <span>React</span></summary>`) {
		t.Fatal("expected the labeled picker before the first reaction")
	}
	for i, user := range []string{"first", "second"} {
		_, err = s.run(votes, "love", now, user, comment.ID)
		must(t, err)
		visible, picker, _ := strings.Cut(view("first"), `<details class="reaction-picker"`)
		if !strings.Contains(picker, `<summary aria-label="React · You chose Love">`+string(icon("react+"))+`</summary>`) {
			t.Fatal("expected the smile with a plus and the current reaction in its accessible label")
		}
		if !strings.Contains(visible, `<span class="reaction-counts" role="group"`) ||
			!strings.Contains(visible, `aria-label="Love, `+num(int64(i+1))+`, including yours"`) ||
			strings.Count(visible, `#love"`) != 1 {
			t.Fatal("one reaction type should show its count without a disclosure")
		}
	}
	for user, op := range map[string]string{"third": "insightful", "fourth": "sad"} {
		_, err = s.run(votes, op, now, user, comment.ID)
		must(t, err)
	}
	for _, user := range []string{"", "writer", "reader", "first"} {
		html := view(user)
		visible, _, picker := strings.Cut(html, `<details class="reaction-picker"`)
		if picker != (user == "reader" || user == "first") {
			t.Fatalf("wrong picker permissions for %q", user)
		}
		if user == "reader" && !strings.Contains(html, `<summary aria-label="React">`+string(icon("react+"))+`</summary>`) {
			t.Fatal("expected the smile with a plus next to the reaction counts")
		}
		if strings.Count(visible, `class="reaction-counts"`) != 1 ||
			!strings.Contains(visible, `aria-label="Love, 2`) || !strings.Contains(visible, `aria-label="Insightful, 1"`) ||
			!strings.Contains(visible, `aria-label="Sad, 1"`) || !strings.Contains(visible, `#sad"`) ||
			strings.Contains(visible, `#fun"`) || strings.Contains(visible, `#wtf"`) ||
			strings.Contains(visible, `class="mine"`) != (user == "first") {
			t.Fatalf("incorrect reactions outside the picker for %q", user)
		}
	}
	// All types remain visible, with ties in picker order.
	for _, name := range []string{"fifth", "sixth", "seventh"} {
		founder(t, s, name)
		_, err = s.run(votes, "thanks", now, name, comment.ID)
		must(t, err)
	}
	_, counts, _ := strings.Cut(view(""), `<div class="reactions">`)
	counts, _, _ = strings.Cut(counts, "</div>")
	if strings.Contains(counts, "<details") || strings.Count(counts, `class="reaction-icon"`) != 4 {
		t.Fatal("expected one visible icon per reaction type without a disclosure")
	}
	for _, name := range []string{"thanks", "love", "insightful", "sad"} {
		var found bool
		_, counts, found = strings.Cut(counts, string(reactionIcons[name].icon))
		if !found {
			t.Fatalf("missing or out-of-order reaction %s", name)
		}
	}
	q.Now += 14 * 86400
	if html := view("reader"); strings.Contains(html, "reaction-picker") || !strings.Contains(html, `aria-label="Love, 2"`) {
		t.Fatal("closed voting should keep the counts")
	}
}

func TestReviewDetails(t *testing.T) {
	s, now, key := moderatorFixture(t)
	insert := func(it *item) int64 {
		t.Helper()
		_, err := s.insert(it, "operator", "", "", now)
		must(t, err)
		return it.ID
	}
	text := strings.Repeat("Long story. ", 15) + "End of the article."
	first := insert(&item{Sub: "music", content: content{Title: "First story", Text: text}})
	second := insert(&item{Sub: "music", content: content{Title: "Destination story"}})
	home := insert(&item{content: content{Title: "Out of scope"}})
	comment := insert(&item{Root: first, Parent: first, content: content{Text: "A comment"}})
	_, err := s.run(moderate, "report", now, "bruno", first, 1, false, "spam")
	must(t, err)
	local := authorRequest(t, s, "alice", now)
	must(t, local.login("alice", key))
	session := local.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	view := func(path string, status int, want ...string) {
		t.Helper()
		body := getPage(t, local.app, path, status, session).Body.String()
		for _, part := range append(want, `class="panel review"`, `href="/review?sub=music"`) {
			if !strings.Contains(body, part) {
				t.Errorf("%s missing %q", path, part)
			}
		}
		for _, part := range []string{"Out of scope", `class="review-alert"`, `action="/vote"`, `action="/comment"`, `class="save-share"`} {
			if strings.Contains(body, part) {
				t.Errorf("%s unexpectedly includes %q", path, part)
			}
		}
	}
	path := "/review?id=" + num(first)
	view(path, 200, "Moderate story", "End of the article.", "Spam or advertising × 1", `value="pin"`, `value="exclude"`, `name="target"`, `value="remove"`)
	view("/review?id="+num(comment), 200, "First story", "A comment", "Hide comment", `value="remove"`)
	view(path+"&target="+num(second), 200, "Merge stories", "Destination story", `value="merge"`, `href="`+path+`"`)
	for _, target := range []string{"invalid", num(first), num(comment), num(home)} {
		view(path+"&target="+target, 400, `role="alert"`, "Preview merge")
	}
	view(path+"&target=9999", 404, `role="alert"`, "Preview merge")
	getPage(t, local.app, "/review?id="+num(home)+"&target="+num(second), 404, session)

	must(t, local.decide(pinForm("pin", "top:music", second, 0)))
	view("/review?id="+num(second), 200, `value="unpin"`)
	view(path, 200, "Replace pin", "Destination story")
	global := authorRequest(t, s, "operator", now)
	f := pinForm("exclude", "top:music", first, second)
	f.Set("sub", "music")
	must(t, global.decide(f))
	if got := global.w.Header().Get("Location"); got != path+"&sub=music" {
		t.Fatalf("lost community after exclusion: %s", got)
	}
	view(path, 200, `value="restore"`)
}

func TestFreePrivacyReport(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	for _, name := range []string{"alice", "bob", "carol"} {
		founder(t, s, name)
	}
	_, err := s.insert(&item{content: content{Title: "Story"}}, "alice", "", "", now)
	must(t, err)
	_, err = s.insert(&item{Root: 1, Parent: 1, content: content{Text: "Comment"}}, "alice", "", "", now)
	must(t, err)
	_, err = s.do("HSET", s.prefix+"u:bob", "balance", 0)
	must(t, err)
	q := authorRequest(t, s, "bob", now)
	q.Reports = 3
	q.model = &moderator{}
	for _, id := range []string{"1", "2"} {
		f := url.Values{"action": {"report"}, "id": {id}, "reason": {"privacy"}, "cost": {"1"}, "confirm": {"report"}, "version": {"0"}}
		must(t, q.vote(f))
		must(t, q.vote(f))
		it, err := s.get(number(id), "bob")
		must(t, err)
		if it.Reports != 1 || !it.Reported || it.Status != "live" || it.Score != 0 {
			t.Fatal("wrong privacy flag state")
		}
	}
	balance(t, s, "bob", 0)
	for key, n := range map[string]int{"check": 2, "check:": 2, "screen": 0} {
		got, err := redis.Int(s.do("ZCARD", s.prefix+key))
		must(t, err)
		if got != n {
			t.Errorf("%s = %d, want %d", key, got, n)
		}
	}
	// A privacy flag arriving after a regular report cancels automatic
	// screening and must not accept a stale result from a worker.
	_, err = s.run(moderate, "keep", now, "alice", 2, "")
	must(t, err)
	_, err = s.run(moderate, "report", now, "carol", 2, 1, true, "spam", 0)
	must(t, err)
	_, err = s.run(moderate, "report", now, "alice", 2, 3, true, "privacy", 0)
	refused(t, err)
	founder(t, s, "daria")
	_, err = s.run(moderate, "report", now, "daria", 2, 3, true, "privacy", 0)
	must(t, err)
	_, err = s.run(labelReview, 2, 0, "spam")
	must(t, err)
	got, err := s.get(2, "")
	must(t, err)
	n, err := redis.Int(s.do("ZCARD", s.prefix+"screen"))
	must(t, err)
	if n != 0 || got.Review != "" || got.Reports != 2 {
		t.Fatal("privacy report allowed automated review")
	}
	balance(t, s, "carol", 4095)
	balance(t, s, "daria", 4096)
}
