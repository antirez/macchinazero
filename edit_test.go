package main

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func authorRequest(t *testing.T, s *store, name string, now int64) *request {
	t.Helper()
	a, err := newApp(s, "https://example.test")
	must(t, err)
	user, err := s.lookup(name)
	must(t, err)
	return &request{app: a, Now: now, User: user,
		w: httptest.NewRecorder(), r: httptest.NewRequest("POST", "/edit", nil)}
}

func checkBodyGone(t *testing.T, s *store, it *item) {
	t.Helper()
	d, key, slot := s.location(it)
	c := d.pool.Get()
	defer c.Close()
	if _, err := redis.Bytes(c.Do(d.get, key, slot)); err != redis.ErrNil {
		t.Fatalf("original body still readable for %d: %v", it.ID, err)
	}
	for _, field := range []string{"replacement", "story_text"} {
		present, err := redis.Bool(s.do("HEXISTS", s.prefix+"i:"+num(it.ID), field))
		must(t, err)
		if present {
			t.Fatal("edited body survived deletion")
		}
	}
}

func TestAuthorStoryChanges(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	_, err := s.run(accounts, "register", now, "writer", digest(token()), token(), "network", "network", 192)
	must(t, err)
	founder(t, s, "moderator")
	q := authorRequest(t, s, "writer", now)
	other := authorRequest(t, s, "moderator", now)
	post := &item{content: content{Title: "Original", URL: "https://example.org/", Text: "Introduction"}}
	duplicate, err := linkKey(post.URL)
	must(t, err)
	_, err = s.insert(post, "writer", duplicate, "", now)
	must(t, err)
	_, err = s.run(votes, "up", now, "moderator", post.ID)
	must(t, err)
	form := url.Values{"id": {"1"}, "version": {"0"}, "title": {"New\nline"}, "text": {"Updated introduction"}, "url": {"https://invalid.test"}}
	refused(t, q.post("/edit", form))
	form.Set("title", "Città nuova")
	refused(t, other.post("/edit", form))
	refused(t, other.post("/delete", url.Values{"id": {"1"}, "confirm": {"yes"}, "version": {"0"}}))
	_, err = s.run(moderate, "edit", now, "moderator", post.ID, "original", 0, "Forgery", "forgery")
	refused(t, err)
	q.Now = now + editWindow - 1
	must(t, q.post("/edit", form))
	form.Set("title", "Stale edit")
	refused(t, q.post("/edit", form))
	form.Set("confirm", "yes")
	refused(t, q.post("/delete", form))
	form.Set("version", "1")
	q.Now++
	refused(t, q.post("/edit", form))
	must(t, (&page{request: q}).authorForm("/delete", "1"))
	q.Now = now + deleteWindow
	refused(t, q.post("/delete", form))
	got, err := s.get(1, "moderator")
	must(t, err)
	if got.Title != "Città nuova" || got.URL != post.URL || got.Text != "Updated introduction" ||
		got.Time != now || got.Seq != 1 || got.Version != 1 || got.Vote != "up" || got.Score != 1 {
		t.Fatal("an edit changed the URL, votes or publication details")
	}
	r := row{&page{request: q}, got}
	if r.CanEdit() || r.CanDelete() || !r.CanAnonymize() {
		t.Fatal("expired story controls")
	}
	index := func(key string, want int) {
		t.Helper()
		n, err := redis.Int(s.do("ZCARD", s.prefix+key))
		must(t, err)
		if n != want {
			t.Fatalf("%s has %d entries, want %d", key, n, want)
		}
	}
	index("word:original", 0)
	index("word:citta", 1)
	index("domain:example.org", 1)
	q.Now--
	form.Del("confirm")
	refused(t, q.post("/delete", form))
	form.Set("confirm", "yes")
	must(t, q.post("/delete", form))
	refused(t, q.post("/delete", form))
	checkBodyGone(t, s, post)
	for _, key := range []string{"word:citta", "word:nuova", "domain:example.org", "by:writer", "top", "new", "purge"} {
		index(key, 0)
	}
	balance(t, s, "writer", 38)
	_, err = s.insert(&item{content: post.content}, "moderator", duplicate, "", now+deleteWindow)
	must(t, err)
}

func TestAuthorCommentDeletion(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "poster")
	legacyFounder(t, s, "commenter")
	q := authorRequest(t, s, "commenter", now)
	story := authorRequest(t, s, "poster", now)
	_, err := s.insert(&item{content: content{Title: "A story"}}, "poster", "", "", now)
	must(t, err)
	// The confirmation page was opened before the first comment arrived.
	deletion := url.Values{"id": {"1"}, "version": {"0"}, "confirm": {"yes"}}
	p := &page{request: story}
	must(t, p.authorForm("/delete", "1"))
	parent := &item{Root: 1, Parent: 1, content: content{Text: "Private original"}}
	_, err = s.insert(parent, "commenter", "", "", now)
	must(t, err)
	earlierComment(t, s, parent)
	refused(t, story.post("/delete", deletion))
	refused(t, p.authorForm("/delete", "1"))
	_, err = s.insert(&item{Root: 1, Parent: 2, content: content{Text: "Surviving child"}}, "poster", "", "", now)
	must(t, err)
	_, err = s.run(moderate, "report", now, "poster", 2, 1, false)
	must(t, err)
	view := func(path string) string {
		t.Helper()
		w := httptest.NewRecorder()
		story.ServeHTTP(w, httptest.NewRequest("GET", story.origin+path, nil))
		if w.Code != 200 {
			t.Fatalf("GET %s returned %d", path, w.Code)
		}
		return w.Body.String()
	}
	if !strings.Contains(view("/item/1/a_story"), "Private original") {
		t.Fatal("missing original")
	}
	f := url.Values{"id": {"2"}, "version": {"0"}, "text": {"  \t"}}
	refused(t, q.post("/edit", f))
	f.Set("text", "Changed <script>bad()</script>")
	refused(t, story.post("/edit", f))
	must(t, q.post("/edit", f))
	body := view("/item/1/a_story")
	if !strings.Contains(body, "Changed &lt;script&gt;") || strings.Contains(body, "Private original") {
		t.Fatal("stale or unescaped edit")
	}
	// An asynchronous label for the original text may arrive after an edit.
	_, err = s.run(labelReview, 2, 0, "ok")
	must(t, err)
	flagged, err := s.get(2, "poster")
	must(t, err)
	if flagged.Reports != 1 || !flagged.Reported || flagged.Review != "" {
		t.Fatal("edit cleared reports or retained an obsolete label")
	}
	f.Set("version", "1")
	q.Now = now + editWindow
	refused(t, q.post("/edit", f))
	q.Now = now + 30*86400
	f.Set("confirm", "yes")
	must(t, q.post("/delete", f))
	checkBodyGone(t, s, parent)
	for _, path := range []string{"/item/1/a_story", "/item/1/a_story?focus=2", "/item/1/a_story?show=new"} {
		page := view(path)
		for _, hidden := range []string{"commenter", "Private original", "Changed", "hidden by a moderator"} {
			if strings.Contains(page, hidden) {
				t.Fatal("deleted content or author leaked", path, hidden)
			}
		}
		if !strings.Contains(page, "deleted comment") || !strings.Contains(page, "Surviving child") ||
			strings.Contains(page, `class="notice" id="c2"`) {
			t.Fatal("missing tombstone or reply", path)
		}
		if strings.HasSuffix(path, "?show=new") {
			if !strings.Contains(page, `href="/item/1/a_story#c2">↳ deleted comment</a>`) {
				t.Fatal("missing link to deleted parent", path)
			}
			continue
		}
		// The parent keeps its place and navigation, never the author's
		// profile, badges or controls. Its child is still a normal comment.
		_, branch, found := strings.Cut(page, `<article class="comment" id="c2">`)
		row, _, replies := strings.Cut(branch, `<div class="branch">`)
		if !found || !replies || !strings.Contains(row, `src="/static/deleted.svg"`) ||
			!strings.Contains(row, `<em>this comment was deleted</em>`) ||
			!strings.Contains(row, `href="#c2"`) || !strings.Contains(row, `class="fold link"`) {
			t.Fatal("incomplete deleted parent", path)
		}
		if strings.Count(row, " disabled") != 2 || !strings.Contains(row, "<b>0</b>") {
			t.Fatal("expected disabled arrows and the settled score", path)
		}
		for _, hidden := range []string{"/u/", "mod-badge", "comment-controls", "<form"} {
			if strings.Contains(row, hidden) {
				t.Fatal("unexpected content in deleted parent", path, hidden)
			}
		}
	}
	for _, key := range []string{"by:commenter", "check", "replies:poster"} {
		n, err := redis.Int(s.do("ZCARD", s.prefix+key))
		must(t, err)
		if n != 0 {
			t.Fatal("stale reference", key)
		}
	}
	f.Set("id", "3")
	f.Set("version", "0")
	must(t, story.post("/delete", f))
	// The last reply is gone. Neither deleted comment belongs in the
	// thread, but old permalinks still explain what happened.
	if page := view("/item/1/a_story"); !strings.Contains(page, "No comments yet.") || strings.Contains(page, `class="comment-row"`) {
		t.Fatal("empty deleted branch still visible")
	}
	for _, id := range []string{"2", "3"} {
		page := view("/item/1/a_story?focus=" + id)
		if !strings.Contains(page, `class="notice" id="c`+id+`"`) ||
			strings.Contains(page, `class="comment-row"`) || strings.Contains(page, "commenter") {
			t.Fatal("incorrect deleted comment permalink", id)
		}
	}
	// Even a zero visible count must not allow thread deletion.
	refused(t, story.post("/delete", deletion))
	refused(t, p.authorForm("/delete", "1"))
	unread, err := q.unreadReplies()
	must(t, err)
	if unread != 0 {
		t.Fatal("deleted child left an unread alert")
	}
}

func TestDeletedCommentScore(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	for _, name := range []string{"writer", "reader", "voter"} {
		founder(t, s, name)
	}
	_, err := s.insert(&item{content: content{Title: "Story"}}, "reader", "", "", now)
	must(t, err)
	c := &item{Root: 1, Parent: 1, content: content{Text: "Reply"}}
	_, err = s.insert(c, "writer", "", "", now)
	must(t, err)
	_, err = s.run(votes, "down", now, "reader", c.ID, c.DownvoteCost())
	must(t, err)
	_, err = s.run(votes, "settle", now+60)
	must(t, err)
	// Delete during the second voter's undo window.
	_, err = s.run(votes, "up", now+61, "voter", c.ID)
	must(t, err)
	_, err = s.run(moderate, "delete", now+62, "writer", c.ID, "", 0)
	must(t, err)
	for _, viewer := range []string{"", "reader", "voter"} {
		deleted, err := s.get(c.ID, viewer)
		must(t, err)
		if deleted.Score != -1 || deleted.Vote != "" || deleted.Undo {
			t.Fatalf("expected only the settled score for %q", viewer)
		}
	}
	_, err = s.run(votes, "settle", now+121)
	must(t, err)
	balance(t, s, "voter", 4096)
	_, err = s.run(votes, "up", now+122, "voter", c.ID)
	refused(t, err)
}

func TestReportAfterRewrite(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	for _, name := range []string{"poster", "reader", "editor"} {
		founder(t, s, name)
	}
	_, err := s.insert(&item{content: content{Title: "Question"}}, "poster", "", "", now)
	must(t, err)
	_, err = s.insert(&item{Root: 1, Parent: 1, content: content{Text: "First"}}, "poster", "", "", now)
	must(t, err)
	report := func(who string) {
		t.Helper()
		_, err := s.run(moderate, "report", now, who, 2, 1, false)
		must(t, err)
	}
	check := func(count int, reported bool) {
		t.Helper()
		it, err := s.get(2, "reader")
		must(t, err)
		if it.Reports != count || it.Reported != reported {
			t.Fatalf("got count %d reported %v, want %d %v", it.Reports, it.Reported, count, reported)
		}
	}
	report("reader")
	_, err = s.run(moderate, "keep", now, "editor", 2, "")
	must(t, err)
	report("reader")
	check(0, true)
	report("editor")
	_, err = s.run(moderate, "edit", now, "poster", 2, "", 0, "Second", "")
	must(t, err)
	report("editor")
	check(1, false)
	report("reader")
	check(2, true)
}

func TestStoryTextEdits(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	q := authorRequest(t, s, "writer", now)
	story := &item{content: content{Title: "News", URL: "https://example.test/article", Text: "Original"}}
	_, err := s.insert(story, "writer", "", "", now)
	must(t, err)
	form := url.Values{"id": {"1"}, "version": {"0"}, "title": {"News"}}
	check := func(title, text string, version int64) {
		t.Helper()
		got, err := s.get(1, "")
		must(t, err)
		if got.Title != title || got.Text != text || got.Version != version || got.URL != story.URL {
			t.Fatal("incorrect story fields after edit")
		}
		pin, err := redis.Int64(s.do("HGET", s.prefix+"pins", "top"))
		must(t, err)
		if pin != story.ID {
			t.Fatal("editing a story changed the pin")
		}
	}
	must(t, q.decide(pinForm("pin", "top", 1, 0)))
	form.Set("text", "Original")
	must(t, q.post("/edit", form))
	check("News", "Original", 0)
	refused(t, q.decide(pinForm("pin", "top", 1, 0)))
	form.Set("text", "Revised")
	must(t, q.post("/edit", form))
	check("News", "Revised", 1)
	refused(t, q.post("/edit", form))
	form.Set("version", "1")
	form.Set("text", strings.Repeat("x", 5001))
	refused(t, q.post("/edit", form))
	form.Set("text", "  ")
	must(t, q.post("/edit", form))
	check("News", "", 2)
	// A browser with the old title-only form must never resurrect the body.
	form.Del("text")
	form.Set("version", "2")
	form.Set("title", "Update")
	must(t, q.post("/edit", form))
	check("Update", "", 3)
	form.Set("version", "3")
	form.Set("text", "Added again")
	must(t, q.post("/edit", form))
	check("Update", "Added again", 4)

	_, err = s.insert(&item{content: content{Title: "Text only", Text: "Keep me"}}, "writer", "", "", now)
	must(t, err)
	// A forged URL cannot make an otherwise empty text post valid.
	refused(t, q.post("/edit", url.Values{"id": {"2"}, "title": {"Text only"}, "text": {""}, "url": {"https://example.org/"}, "version": {"0"}}))
	must(t, q.decide(url.Values{"decision": {"remove"}, "id": {"1"}}))
	checkBodyGone(t, s, story)
}

func TestCommentSaveAndContinue(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	founder(t, s, "reader")
	_, err := s.insert(&item{content: content{Title: "Test story"}}, "reader", "", "", now)
	must(t, err)
	_, err = s.insert(&item{Root: 1, Parent: 1, content: content{Text: "Original"}}, "writer", "", "", now)
	must(t, err)
	q := authorRequest(t, s, "writer", now)
	other := authorRequest(t, s, "reader", now)
	form := url.Values{"id": {"2"}, "version": {"0"}, "text": {"**new** [foo](https://example.org) </textarea><script>"}}
	refused(t, other.post("/edit/preview", form))
	refused(t, other.post("/edit/preview", url.Values{"id": {"1"}, "version": {"0"}, "text": {"story"}}))
	refused(t, q.post("/edit/preview", url.Values{"id": {"2"}, "version": {"0"}, "text": {strings.Repeat("x", 4001)}}))
	fragment := `<div id="comment-preview" class="body">` + string(body(form.Get("text"))) + "</div>"
	for range 6 {
		w := httptest.NewRecorder()
		q.w = w
		must(t, q.post("/edit/preview", form))
		if w.Body.String() != fragment {
			t.Fatal("live preview differs from published rendering", w.Body.String())
		}
	}
	form.Set("action", "preview")
	refused(t, other.post("/edit", form))
	for i := 0; i < 6; i++ {
		q.w = httptest.NewRecorder()
		must(t, q.post("/edit", form))
	}
	draft := q.w.(*httptest.ResponseRecorder).Body.String()
	if !strings.Contains(draft, "&lt;/textarea&gt;&lt;script&gt;") ||
		strings.Contains(draft, "</textarea><script>") || !strings.Contains(draft, "Unsaved changes") ||
		!strings.Contains(draft, fragment) {
		t.Fatal("legacy preview did not preserve and render the unsaved draft")
	}
	item, err := s.get(2, "reader")
	must(t, err)
	if item.Text != "Original" || item.Version != 0 {
		t.Fatal("preview modified the published comment")
	}
	form.Del("action")
	save := func(where string) {
		t.Helper()
		w := httptest.NewRecorder()
		q.w = w
		must(t, q.post("/edit", form))
		if w.Code != 303 || w.Header().Get("Location") != where {
			t.Fatalf("save returned %d %q", w.Code, w.Header().Get("Location"))
		}
		q.r = httptest.NewRequest("GET", where, nil)
		w = httptest.NewRecorder()
		q.w = w
		must(t, q.read("/edit"))
		html := w.Body.String()
		if !strings.Contains(html, `role="status">Saved`) || !strings.Contains(html, string(body(form.Get("text")))) ||
			!strings.Contains(html, "Back to thread") || !strings.Contains(html, "format-help") ||
			!strings.Contains(html, "<button>Save</button>") || strings.Contains(html, ">Preview<") ||
			!strings.Contains(html, `id="comment-preview"`) || !strings.Contains(html, "[label](https://example.com)") {
			t.Fatal("saved comment did not reopen with one Save button and formatting help")
		}
		q.r = httptest.NewRequest("POST", "/edit", nil)
	}
	save("/edit?id=2&saved=1")
	refused(t, q.post("/edit/preview", form))
	form.Set("action", "preview")
	refused(t, q.post("/edit", form))
	form.Set("version", "1")
	form.Del("action")
	save("/edit?id=2&saved=1")
	form.Set("text", "*second*")
	save("/edit?id=2&saved=2")
	form.Set("action", "preview")
	form.Set("version", "2")
	q.Now += editWindow
	refused(t, q.post("/edit", form))
	refused(t, q.post("/edit/preview", form))
}
