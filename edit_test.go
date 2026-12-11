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
	for _, field := range []string{"replacement", "story_text", "story_url"} {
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
	form := url.Values{"id": {"1"}, "version": {"0"}, "title": {"New\nline"}, "text": {"Updated introduction"}}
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
	refused(t, q.post("/delete", form))
	got, err := s.get(1, "moderator")
	must(t, err)
	if got.Title != "Città nuova" || got.URL != post.URL || got.Text != "Updated introduction" ||
		got.Time != now || got.Seq != 1 || got.Version != 1 || got.Vote != "up" || got.Score != 1 {
		t.Fatal("an edit changed the URL, votes or publication details")
	}
	r := row{&page{request: q}, got}
	if r.CanEdit() || r.CanDelete() {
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
	q.Now--
	form.Del("confirm")
	refused(t, q.post("/delete", form))
	form.Set("confirm", "yes")
	must(t, q.post("/delete", form))
	refused(t, q.post("/delete", form))
	checkBodyGone(t, s, post)
	for _, key := range []string{"word:citta", "word:nuova", "by:writer", "top", "new", "purge"} {
		index(key, 0)
	}
	balance(t, s, "writer", 38)
	_, err = s.insert(&item{content: post.content}, "moderator", duplicate, "", now+editWindow)
	must(t, err)
}

func TestAuthorCommentDeletion(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "poster")
	founder(t, s, "commenter")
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
	if !strings.Contains(view("/item/1"), "Private original") {
		t.Fatal("missing original")
	}
	f := url.Values{"id": {"2"}, "version": {"0"}, "text": {"  \t"}}
	refused(t, q.post("/edit", f))
	f.Set("text", "Changed <script>bad()</script>")
	refused(t, story.post("/edit", f))
	must(t, q.post("/edit", f))
	body := view("/item/1")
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
	for _, path := range []string{"/item/1", "/item/1?show=new"} {
		page := view(path)
		for _, hidden := range []string{"commenter", "Private original", "Changed", "hidden by a moderator"} {
			if strings.Contains(page, hidden) {
				t.Fatal("deleted content or author leaked", path, hidden)
			}
		}
		if !strings.Contains(page, "[deleted by user]") || !strings.Contains(page, "Surviving child") {
			t.Fatal("missing tombstone or reply", path)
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
	// Even a zero visible count must not allow thread deletion.
	refused(t, story.post("/delete", deletion))
	refused(t, p.authorForm("/delete", "1"))
	unread, err := q.unreadReplies()
	must(t, err)
	if unread != 0 {
		t.Fatal("deleted child left an unread alert")
	}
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
	must(t, q.decide(url.Values{"decision": {"pin"}, "feed": {"top"}, "id": {"1"}, "previous": {"0"}, "version": {"1"}}))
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
	// A text post needs a body unless the same edit adds a link.
	refused(t, q.post("/edit", url.Values{"id": {"2"}, "title": {"Text only"}, "text": {""}, "version": {"0"}}))
	must(t, q.decide(url.Values{"decision": {"remove"}, "id": {"1"}}))
	checkBodyGone(t, s, story)
}

func TestStoryLinkEdits(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	founder(t, s, "reader")
	q := authorRequest(t, s, "writer", now)
	const first, taken, second = "https://example.test/article", "https://example.org/taken", "https://Example.net/new?utm_source=mz"
	publish := func(author, title, link, text string) (*item, error) {
		t.Helper()
		it := &item{content: content{Title: title, URL: link, Text: text}}
		duplicate := ""
		if link != "" {
			var err error
			duplicate, err = linkKey(link)
			must(t, err)
		}
		_, err := s.insert(it, author, duplicate, "", now)
		return it, err
	}
	story, err := publish("writer", "News", first, "")
	must(t, err)
	_, err = publish("reader", "Elsewhere", taken, "")
	must(t, err)
	form := url.Values{"id": {"1"}, "version": {"0"}, "title": {"News"}, "text": {""}}
	edit := func(link string) error {
		t.Helper()
		form.Set("url", link)
		return q.post("/edit", form)
	}
	check := func(id int64, link, text string, version int64) {
		t.Helper()
		got, err := s.get(id, "")
		must(t, err)
		if got.URL != link || got.Text != text || got.Version != version || got.Time != now {
			t.Fatalf("story %d has link %q, text %q and version %d", id, got.URL, got.Text, got.Version)
		}
	}
	// The reservation follows the current link and keeps the original deadline.
	reserved := func(link string, id int64) {
		t.Helper()
		key, err := linkKey(link)
		must(t, err)
		owner, err := redis.Int64(s.do("GET", s.prefix+"url:"+key))
		if err != nil && err != redis.ErrNil {
			t.Fatal(err)
		}
		ttl, err := redis.Int64(s.do("TTL", s.prefix+"url:"+key))
		must(t, err)
		if owner != id || id != 0 && (ttl <= 604800-editWindow || ttl > 604800) {
			t.Fatalf("%s is reserved for story %d with TTL %d, want %d", link, owner, ttl, id)
		}
	}
	must(t, q.decide(pinForm("pin", "top", 1, 0)))
	must(t, edit(first))
	check(1, first, "", 0)
	for _, link := range []string{taken, taken + "?utm_medium=feed#top", "ftp://example.net/file",
		"https://user@example.net/", "javascript:alert(1)", "example.net", ""} {
		refused(t, edit(link))
	}
	check(1, first, "", 0)
	refused(t, q.decide(pinForm("pin", "top", 1, 0)))
	edits, err := redis.Int(s.do("ZCARD", s.prefix+"edits:writer"))
	must(t, err)
	if edits != 0 {
		t.Fatal("a refused link consumed the edit quota")
	}
	// Another anchor is the same link for the duplicate check.
	q.Now += 3600
	must(t, edit(first+"#summary"))
	check(1, first+"#summary", "", 1)
	reserved(first, 1)
	must(t, q.decide(url.Values{"decision": {"pin"}, "feed": {"top"}, "id": {"1"}, "previous": {"0"}, "version": {"1"}}))
	refused(t, edit(second))
	form.Set("version", "1")
	must(t, edit(second))
	check(1, second, "", 2)
	reserved(second, 1)
	reserved(first, 0)
	must(t, q.decide(url.Values{"decision": {"pin"}, "feed": {"top"}, "id": {"1"}, "previous": {"0"}, "version": {"2"}}))
	_, err = publish("reader", "Repost", "https://example.net/new", "")
	refused(t, err)
	_, err = publish("reader", "Released", first, "")
	must(t, err)
	refused(t, edit(first))

	w := httptest.NewRecorder()
	q.ServeHTTP(w, httptest.NewRequest("GET", q.origin+"/item/1", nil))
	if page := w.Body.String(); !strings.Contains(page, `href="`+second+`"`) || strings.Contains(page, first) {
		t.Fatal("the discussion does not show the edited link")
	}
	q.r = httptest.NewRequest("GET", "/edit?id=1", nil)
	w = httptest.NewRecorder()
	q.w = w
	must(t, q.read("/edit"))
	if !strings.Contains(w.Body.String(), `name="url" value="`+second+`"`) {
		t.Fatal("the edit form does not offer the current link")
	}
	q.r = httptest.NewRequest("POST", "/edit", nil)

	// A link can become a text post and a text post can gain a link.
	form.Set("version", "2")
	form.Set("text", "Now a discussion")
	must(t, edit(""))
	check(1, "", "Now a discussion", 3)
	reserved(second, 0)
	if present, err := redis.Bool(s.do("HEXISTS", s.prefix+"i:1", "duplicate")); err != nil || present {
		t.Fatal("a cleared link kept its duplicate key", err)
	}
	question, err := publish("writer", "Question", "", "Details")
	must(t, err)
	form = url.Values{"id": {num(question.ID)}, "version": {"0"}, "title": {"Question"}, "text": {""}}
	refused(t, edit(""))
	refused(t, edit(first))
	check(question.ID, "", "Details", 0)
	// Without a text field the body stays, as for the title-only form.
	form.Del("text")
	must(t, edit(second))
	check(question.ID, second, "Details", 1)
	reserved(second, question.ID)
	form.Set("version", "1")
	form.Set("text", "")
	must(t, edit(second))
	check(question.ID, second, "", 2)
	// A browser with the older form must never drop the link.
	form.Del("url")
	form.Set("version", "2")
	form.Set("title", "Answer")
	q.Now += 600
	must(t, q.post("/edit", form))
	check(question.ID, second, "", 3)
	form.Set("version", "3")
	form.Set("confirm", "yes")
	must(t, q.post("/delete", form))
	reserved(second, 0)
	checkBodyGone(t, s, question)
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
	form := url.Values{"id": {"2"}, "version": {"0"}, "text": {"**new** </textarea><script>"}, "action": {"preview"}}
	refused(t, other.post("/edit", form))
	for i := 0; i < 6; i++ {
		q.w = httptest.NewRecorder()
		must(t, q.post("/edit", form))
	}
	draft := q.w.(*httptest.ResponseRecorder).Body.String()
	if !strings.Contains(draft, "**new** &lt;/textarea&gt;&lt;script&gt;") ||
		strings.Contains(draft, "</textarea><script>") || !strings.Contains(draft, "Unsaved changes") ||
		!strings.Contains(draft, `<div class="body">Original</div>`) {
		t.Fatal("legacy preview did not preserve the unsaved draft and the saved comment separately")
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
			!strings.Contains(html, "Saved comment") {
			t.Fatal("saved comment did not reopen with one Save button and formatting help")
		}
		q.r = httptest.NewRequest("POST", "/edit", nil)
	}
	save("/edit?id=2&saved=1")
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
}
