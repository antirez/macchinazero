package main

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func TestRepliesAfterStoryRemoval(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	key := founder(t, s, "writer")
	founder(t, s, "reader")
	q := authorRequest(t, s, "writer", now)
	must(t, q.login("writer", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	post := func(author string, root, parent int64) int64 {
		t.Helper()
		it := &item{Root: root, Parent: parent, content: content{Text: "Reply"}}
		_, err := s.insert(it, author, "", "", now)
		must(t, err)
		return it.ID
	}
	// Four older responses to a removed story once created an empty
	// second page, despite exactly 25 visible replies.
	old := post("writer", 0, 0)
	for i := 0; i < 4; i++ {
		post("reader", old, old)
	}
	_, err := s.run(moderate, "remove", now, "writer", old, "")
	must(t, err)
	root := post("writer", 0, 0)
	parent := post("writer", root, root)
	for i := feedSize; i >= 1; i-- {
		if i == 10 || i == 19 {
			id := post("reader", root, parent)
			// Recover the old unordered unread set without marking it read.
			_, err = s.do("SADD", s.prefix+"unread:writer", id)
			must(t, err)
			_, err = s.do("ZREM", s.prefix+"alerts:writer", id)
			must(t, err)
		} else {
			post("reader", root, root)
		}
	}
	must(t, s.upgrade(inboxUpgrade))
	must(t, s.upgrade(inboxUpgrade))
	body := getPage(t, q.app, "/replies", 200, session).Body.String()
	if strings.Count(body, `data-unread="`) != 2 || strings.Count(body, `class="comment"`) != 3 || !strings.Contains(body, "data-mark-read") {
		t.Fatal("unread replies were buried under story responses")
	}
	body = getPage(t, q.app, "/replies?show=all", 200, session).Body.String()
	if strings.Count(body, `class="comment"`) != feedSize+1 || strings.Contains(body, `class="pager"`) {
		t.Fatal("removed replies created a phantom page")
	}
	getPage(t, q.app, "/replies?page=2", 303, session)
	n, err := q.unreadReplies()
	must(t, err)
	if n != 2 {
		t.Fatal("a GET or upgrade acknowledged replies")
	}
	// Subsequent story removals must also drop both kinds of inbox rows.
	_, err = s.run(moderate, "remove", now, "writer", root, "")
	must(t, err)
	must(t, s.finishModeration())
	for _, index := range []string{"replies:writer", "direct:writer", "alerts:writer", "comments", "activity:writer", "activity:reader", "answers:" + num(parent)} {
		count, err := redis.Int(s.do("ZCARD", s.prefix+index))
		must(t, err)
		if count != 0 {
			t.Fatalf("removed thread left %d rows in %s", count, index)
		}
	}
}

func TestDirectReplyHistory(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	key := founder(t, s, "writer")
	founder(t, s, "reader")
	q := authorRequest(t, s, "writer", now)
	must(t, q.login("writer", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	view := func(path string) string {
		t.Helper()
		return getPage(t, q.app, path, 200, session).Body.String()
	}
	post := func(name string, parent int64, text string) int64 {
		t.Helper()
		it := &item{content: content{Title: "Popular story"}}
		if parent != 0 {
			it.Root, it.Parent, it.content = 1, parent, content{Text: text}
		}
		_, err := s.insert(it, name, "", "", now)
		must(t, err)
		return it.ID
	}
	root := post("writer", 0, "")
	post("reader", root, "Story response")
	if html := view("/replies"); !strings.Contains(html, "You haven’t commented yet") || strings.Contains(html, "Story response") {
		t.Fatal("story-only inbox fell back to the mixed feed")
	}
	parent := post("writer", root, "Original comment")
	post("writer", parent, "Self reply")
	first := post("reader", parent, "Oldest reply")
	for i := 0; i < feedSize; i++ {
		post("reader", parent, "Direct reply")
	}
	// Bury the direct replies beyond both a feed page and a migration batch.
	for i := 0; i < 130; i++ {
		post("reader", root, "Story response")
	}
	_, err := s.do("DEL", s.prefix+"direct:writer", s.prefix+"alerts:writer")
	must(t, err)
	_, err = s.do("SET", s.prefix+"inbox:upgrade", "done")
	must(t, err)
	must(t, s.upgrade(inboxUpgrade))
	must(t, s.upgrade(inboxUpgrade))
	_, err = s.do("DEL", s.prefix+"activity:writer", s.prefix+"answers:"+num(parent))
	must(t, err)
	cursor, err := s.run(activityUpgrade)
	must(t, err)
	if cursor == "done" {
		t.Fatal("expected a bounded backfill")
	}
	must(t, s.upgrade(activityUpgrade))
	must(t, s.upgrade(activityUpgrade))
	html := view("/replies")
	if strings.Count(html, "Direct reply") != replyPreview || strings.Count(html, "Original comment") != 1 ||
		strings.Contains(html, "Story response") || strings.Contains(html, "data-unread=") || !strings.Contains(html, "Self reply") ||
		!strings.Contains(html, "View all 26 replies in context") || strings.Contains(html, "Oldest reply") {
		t.Fatal("wrong comment grouping, count, unread state or preview after backfill")
	}
	post("reader", root, "Recent story response")
	if !strings.Contains(view("/replies?show=all"), "Recent story response") {
		t.Fatal("story response lost from All replies")
	}
	_, err = s.run(moderate, "remove", now, "writer", first, "")
	must(t, err)
	if !strings.Contains(view("/replies"), "View all 25 replies in context") {
		t.Fatal("hidden reply still counted")
	}
	if loc := getPage(t, q.app, "/replies?page=2", 303, session).Header().Get("Location"); loc != "/replies?show=comments" {
		t.Fatal("stale page switched inbox views", loc)
	}
}

func TestUnreadCursorSurvivesReceipts(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	founder(t, s, "reader")
	q := authorRequest(t, s, "writer", now)
	for i := 0; i < feedSize+3; i++ {
		it := &item{content: content{Text: "Reply"}}
		author := "writer"
		if i > 0 {
			it.Root, it.Parent = 1, 1
		}
		if i > 1 {
			it.Parent, author = 2, "reader"
		}
		_, err := s.insert(it, author, "", "", now)
		must(t, err)
	}
	first := &page{request: q, Path: "/replies"}
	must(t, first.replies(1, url.Values{}))
	if len(first.Items) != 1 || len(first.UnreadIDs()) != feedSize || first.Next == "" {
		t.Fatal("missing next page")
	}
	form := url.Values{}
	for _, id := range first.UnreadIDs() {
		form.Add("id", num(id))
	}
	_, err := s.insert(&item{Root: 1, Parent: 2, content: content{Text: "Later"}}, "reader", "", "", now)
	must(t, err)
	must(t, q.readReplies(form))
	cursor, err := url.Parse(first.Next)
	must(t, err)
	second := &page{request: q, Path: "/replies"}
	must(t, second.replies(1, cursor.Query()))
	if len(second.UnreadIDs()) != 1 || second.UnreadIDs()[0] != 3 || second.Next != "" {
		t.Fatal("older unread reply skipped")
	}
	n, err := q.unreadReplies()
	must(t, err)
	if n != 2 {
		t.Fatal("receipt cleared an older or newer reply")
	}
}

func TestCommentContextLinks(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	key := founder(t, s, "writer")
	founder(t, s, "reader")
	q := authorRequest(t, s, "writer", now)
	must(t, q.login("writer", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	story := &item{content: content{Title: "The story"}}
	_, err := s.insert(story, "reader", "", "", now)
	must(t, err)
	parent := story.ID
	var comments []*item
	for _, text := range []string{"Top level", "A reply"} {
		it := &item{Root: story.ID, Parent: parent, content: content{Text: text}}
		_, err := s.insert(it, "writer", "", "", now)
		must(t, err)
		_, err = s.run(votes, "save", now, "writer", it.ID)
		must(t, err)
		_, err = s.run(moderate, "report", now, "reader", it.ID, 1, false, "spam")
		must(t, err)
		comments = append(comments, it)
		parent = it.ID
	}

	for _, path := range []string{"/comments", "/u/writer", "/activity", "/saved", "/review"} {
		html := getPage(t, q.app, path, 200, session).Body.String()
		label := "context"
		if path == "/review" {
			label = "View in context →"
			if strings.Contains(html, `href="/edit?id=`) || strings.Contains(html, `href="/delete?id=`) {
				t.Error("review should omit author controls even on the reviewer's own comments")
			}
		}
		for _, it := range comments {
			if !strings.Contains(html, `href="`+it.Link()+`">`+label+`</a>`) {
				t.Errorf("%s missing context for %q", path, it.Text)
			}
		}
		if strings.Contains(html, ">parent</a>") {
			t.Errorf("%s should show context alone outside the discussion", path)
		}
	}
	for _, path := range []string{story.Permalink(), story.Permalink() + "?show=new", story.Permalink() + "?show=new&since=1"} {
		html := getPage(t, q.app, path, 200, nil).Body.String()
		if strings.Contains(html, ">context</a>") || strings.Count(html, `class="comment-row"`) != 2 {
			t.Errorf("%s should show both comments without redundant context links", path)
		}
		prefix := ""
		if path != story.Permalink() {
			prefix = story.Permalink()
		}
		link := `href="` + prefix + commentFragment(comments[0].ID) + `"`
		if prefix == "" {
			parent := `class="parent-link" ` + link + ` aria-label="In reply to writer"`
			if strings.Count(html, `class="parent-link"`) != 1 || !strings.Contains(html, parent) || !strings.Contains(html, "</svg> writer</a>") {
				t.Error("only the nested reply should name and link to its parent")
			}
		} else if strings.Count(html, ">parent</a>") != 1 || !strings.Contains(html, link+`>parent</a>`) {
			t.Errorf("%s should retain the parent link beside its excerpt", path)
		}
		for _, it := range comments {
			if !strings.Contains(html, `href="`+prefix+commentFragment(it.ID)+`"`) {
				t.Errorf("%s missing timestamp permalink for %q", path, it.Text)
			}
		}
	}
}

func TestReplyParentContext(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	key := founder(t, s, "reader")
	founder(t, s, "writer")
	q := authorRequest(t, s, "reader", now)
	must(t, q.login("reader", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	post := func(author string, parent int64, text string) *item {
		t.Helper()
		it := &item{content: content{Title: "The story"}}
		if parent != 0 {
			it.Root, it.Parent, it.content = 1, parent, content{Text: text}
		}
		_, err := s.insert(it, author, "", "", now)
		must(t, err)
		return it
	}
	story := post("reader", 0, "")
	first := post("writer", story.ID, "Direct reply to story")
	parent := post("reader", first.ID, "Old text")
	post("writer", parent.ID, "Answer to parent")
	hidden := post("reader", story.ID, "Private after removal")
	post("writer", hidden.ID, "Answer to hidden")
	deleted := post("reader", story.ID, "Private after deletion")
	post("writer", deleted.ID, "Answer to deleted")
	_, err := s.run(moderate, "edit", now, "reader", parent.ID, "", 0,
		strings.Repeat("Long ", 30)+"**complete** <script>example</script>", "")
	must(t, err)
	_, err = s.run(moderate, "remove", now, "writer", hidden.ID, "")
	must(t, err)
	_, err = s.run(moderate, "delete", now, "reader", deleted.ID, "", 0)
	must(t, err)
	thread := getPage(t, q.app, story.Permalink(), 200, nil).Body.String()
	if strings.Count(thread, `aria-label="In reply to reader"`) != 1 {
		t.Fatal("only replies to visible parents should name their author")
	}
	for _, it := range []*item{hidden, deleted} {
		if !strings.Contains(thread, `href="`+commentFragment(it.ID)+`">parent</a>`) {
			t.Fatal("missing anonymous link to a hidden or deleted parent")
		}
	}

	for _, path := range []string{"/replies?show=unread", "/replies?show=comments", "/replies?show=all"} {
		html := getPage(t, q.app, path, 200, session).Body.String()
		if strings.Contains(html, ">parent</a>") || strings.Count(html, ">context</a>") != strings.Count(html, `class="comment-row"`) {
			t.Errorf("%s should link each reply to its context alone", path)
		}
		if strings.Count(html, `class="branch"`) != 3 || strings.Count(html, "data-unread=") != 3 ||
			strings.Contains(html, "Direct reply to story") != strings.HasSuffix(path, "all") {
			t.Fatal("parent context changed inbox rows or read receipts", path)
		}
		if strings.Count(html, "deleted comment</span>") != 1 || strings.Count(html, "moderated comment</span>") != 1 {
			t.Errorf("%s should distinguish author deletion from moderation", path)
		}
		for _, want := range []string{"The story", parent.Link(), "<strong>complete</strong> &lt;script&gt;",
			"Answer to parent", "this comment was hidden by a moderator", "Answer to hidden",
			"this comment was deleted", "Answer to deleted"} {
			if !strings.Contains(html, want) {
				t.Errorf("%s missing %q", path, want)
			}
		}
		if strings.Contains(html, "Private after") || strings.Contains(html, "Old text") ||
			strings.Contains(html, "<script>example") || strings.Index(html, parent.Link()) > strings.Index(html, "Answer to parent") {
			t.Fatal("parent context out of order or stale", path)
		}
	}
}

func TestCommentActivity(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	q := authorRequest(t, s, "operator", now)
	post := func(name string, parent int64) int64 {
		t.Helper()
		it := &item{Sub: "music", Parent: parent, content: content{Title: "Music", Text: "Notes"}}
		if parent != 0 {
			it.Root = 1
		}
		_, err := s.insert(it, name, "", "", now)
		must(t, err)
		return it.ID
	}
	page := func(first int64) *page {
		t.Helper()
		p := &page{request: q, Path: "/replies"}
		must(t, p.replies(1, url.Values{"show": {"comments"}}))
		if len(p.Items) != 2 || p.Items[0].ID != first || p.Items[0].Source.Title != "Music" {
			t.Fatal("wrong community, activity order or duplicated comment")
		}
		return p
	}
	root := post("operator", 0)
	older := post("operator", root)
	later := post("operator", root)
	_, err := s.run(votes, "fun", now, "bruno", older)
	must(t, err)
	if p := page(later); p.Items[1].Fun != 1 || len(p.UnreadIDs()) != 0 {
		t.Fatal("reaction missing or created a notification")
	}
	replies := []int64{}
	for _, name := range []string{"alice", "bruno", "carol", "elena"} {
		replies = append(replies, post(name, older))
	}
	must(t, s.upgrade(activityUpgrade))
	p := page(older)
	if len(p.UnreadIDs()) != 3 || p.Items[0].DirectReplies != 4 || p.Items[0].Children[0].ID != replies[3] {
		t.Fatal("expected only the three newest replies in the preview")
	}
	f := url.Values{}
	for _, id := range p.UnreadIDs() {
		f.Add("id", num(id))
	}
	must(t, q.readReplies(f))
	if n, err := q.unreadReplies(); err != nil || n != 1 {
		t.Fatal("acknowledged a reply behind the context link")
	}
	// A deeper descendant and an edit must not move this conversation.
	founder(t, s, "reader")
	newer := post("reader", later)
	post("david", replies[3])
	_, err = s.run(moderate, "edit", now, "operator", older, "", 0, "Notes edited", "")
	must(t, err)
	page(later)
	_, err = s.run(moderate, "delete", now, "reader", newer, "", 0)
	must(t, err)
	page(older)
	for _, id := range replies {
		_, err = s.run(moderate, "remove", now, "operator", id, "")
		must(t, err)
	}
	if p = page(later); len(p.Items[1].Children) != 0 || p.Items[1].DirectReplies != 0 {
		t.Fatal("removing all replies should restore the original posting order")
	}
}

func TestMyCommentsCursorAndDeadlines(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	q := authorRequest(t, s, "writer", now)
	root := &item{content: content{Title: "Archive"}}
	_, err := s.insert(root, "writer", "", "", now)
	must(t, err)
	comment := func() {
		t.Helper()
		_, err := s.insert(&item{Root: root.ID, Parent: root.ID, content: content{Text: "Post"}}, "writer", "", "", now)
		must(t, err)
	}
	for range conversationPage + 1 {
		comment()
	}
	first := &page{request: q, Path: "/replies"}
	must(t, first.replies(1, url.Values{}))
	if len(first.Items) != conversationPage || first.Next == "" || first.Mode != "comments" {
		t.Fatal("missing conversations or cursor")
	}
	cursor, err := url.Parse(first.Next)
	must(t, err)
	comment()
	q.Now += 14 * 86400
	last := func() row {
		t.Helper()
		p := &page{request: q, Path: "/replies"}
		must(t, p.replies(1, cursor.Query()))
		if len(p.Items) != 1 || p.Items[0].ID != 2 || p.Next != "" {
			t.Fatal("cursor skipped or repeated a comment")
		}
		return row{p, p.Items[0]}
	}
	if last().CanReply() {
		t.Fatal("offered a reply in a closed discussion")
	}
	_, err = s.run(moderate, "pin", q.Now, "writer", root.ID, "top", 0, 0)
	must(t, err)
	if !last().CanReply() {
		t.Fatal("closed a pinned discussion")
	}
}
