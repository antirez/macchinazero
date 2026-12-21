package main

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/gomodule/redigo/redis"
)

func TestStoryLengths(t *testing.T) {
	for _, tc := range []struct{ n, want int }{
		{1, 4}, {5000, 4}, {5001, 6}, {20000, 6}, {20001, 8},
		{50000, 8}, {50001, 10}, {100000, 10}, {100001, 0},
	} {
		raw := strings.Repeat("🙂", tc.n)
		if got := storyPrice(raw); got != tc.want {
			t.Errorf("%d characters cost %d, want %d", tc.n, got, tc.want)
		}
		_, err := storyText(raw, "")
		if (err != nil) != (tc.n > 100000) {
			t.Errorf("text story of %d characters: %v", tc.n, err)
		}
		_, err = storyText(raw, "https://example.org")
		if (err != nil) != (tc.n > 5000) {
			t.Errorf("link with %d characters: %v", tc.n, err)
		}
	}
	text, err := storyText("  à\r\n"+strings.Repeat("x", 4998)+" \r\n", "")
	must(t, err)
	if storyPrice(text) != 4 || strings.Contains(text, "\r") {
		t.Fatal("billing should match the visible line breaks")
	}
	_, err = commentText(url.Values{"text": {strings.Repeat("x", 4001)}})
	refused(t, err)
}

func TestStoryPriceAndEdits(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	key := founder(t, s, "writer")
	q := authorRequest(t, s, "writer", now)
	text := strings.Repeat("è", 6000)
	f := url.Values{"title": {"A story"}, "byline": {"named"}, "text": {text}, "price": {"4"}}
	// A mismatched price must preserve the draft without creating an item.
	must(t, q.post("/submit", f))
	balance(t, s, "writer", 4096)
	if !strings.Contains(q.w.(*httptest.ResponseRecorder).Body.String(), `name="price" value="6"`) {
		t.Fatal("missing updated quote")
	}
	q.w = httptest.NewRecorder()
	f.Set("price", "6")
	must(t, q.post("/submit", f))
	balance(t, s, "writer", 4090)
	read := func(version int64, want string) {
		t.Helper()
		it, err := s.get(1, "")
		must(t, err)
		if it.Text != want || it.Version != version {
			t.Fatalf("unexpected content or version %d", it.Version)
		}
	}
	read(0, text)
	rows, err := s.items([]int64{1}, "")
	must(t, err)
	if utf8.RuneCountInString(rows[0].Text) > 1001 || !strings.Contains(q.rssEntry(rows[0], now).Description, "Read the full story") {
		t.Fatal("list or feed read an entire long story")
	}
	long := text + strings.Repeat("z", 94000)
	f.Set("id", "1")
	f.Set("version", "0")
	f.Set("text", long)
	f.Set("price", "2")
	q.w = httptest.NewRecorder()
	must(t, q.post("/edit", f))
	read(0, text)
	balance(t, s, "writer", 4090)
	if !strings.Contains(q.w.(*httptest.ResponseRecorder).Body.String(), `name="price" value="4"`) {
		t.Fatal("editing must quote only the difference")
	}
	f.Set("price", "4")
	// The user may spend their balance between opening and saving.
	_, err = s.do("HSET", s.prefix+"u:writer", "balance", 3)
	must(t, err)
	refused(t, q.post("/edit", f))
	read(0, text)
	balance(t, s, "writer", 3)
	_, err = s.do("HSET", s.prefix+"u:writer", "balance", 4090)
	must(t, err)
	must(t, q.post("/edit", f))
	refused(t, q.post("/edit", f))
	read(1, long)
	balance(t, s, "writer", 4086)
	// Keep the opening identical and change only the end.
	long = long[:len(long)-3] + "end"
	f.Set("version", "1")
	f.Set("text", long)
	must(t, q.post("/edit", f))
	read(2, long)
	q.w = httptest.NewRecorder()
	must(t, q.exportAccount(url.Values{"key": {key}}))
	if !strings.Contains(q.w.(*httptest.ResponseRecorder).Body.String(), long) {
		t.Fatal("export truncated the story")
	}
	f.Set("version", "2")
	f.Set("text", "short")
	must(t, q.post("/edit", f))
	read(3, "short")
	checkNoArticle(t, s, 1)
	f.Set("version", "3")
	f.Set("text", long)
	must(t, q.post("/edit", f))
	read(4, long)
	balance(t, s, "writer", 4086)
	u, err := s.lookup("writer")
	must(t, err)
	if u.Spent != 10 {
		t.Fatal("charged twice or missed the length fee")
	}
	p := &page{request: q}
	must(t, p.loadTransactions(3))
	if p.Transactions[0].Reason != "Extended" || p.Transactions[0].Amount != -4 {
		t.Fatal("missing extension receipt")
	}
	must(t, q.post("/delete", url.Values{"id": {"1"}, "version": {"4"}, "confirm": {"yes"}}))
	checkNoArticle(t, s, 1)
}

func checkNoArticle(t *testing.T, s *store, id int64) {
	t.Helper()
	ok, err := redis.Bool(s.do("EXISTS", s.prefix+"i:"+num(id)+":article"))
	must(t, err)
	if ok {
		t.Fatal("stale article text")
	}
}

func TestAnonymousArticleAndRemoval(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	q := authorRequest(t, s, "writer", now)
	text := strings.Repeat("x", 100000)
	must(t, q.post("/submit", url.Values{"byline": {"anonymous"}, "title": {"Anonymous article"}, "text": {text}, "price": {"4"}}))
	balance(t, s, "writer", 4084)
	it, err := s.get(1, "")
	must(t, err)
	u, err := s.lookup("writer")
	must(t, err)
	if !it.Anonymous() || it.Text != text || u.Spent != 0 || it.storyPaid != 0 {
		t.Fatal("wrong anonymous article or public spending")
	}
	_, err = s.run(moderate, "remove", now, "writer", 1, "anonymous article")
	must(t, err)
	checkNoArticle(t, s, 1)
	founder(t, s, "author")
	it = &item{content: content{Title: "Public article", Text: text}}
	_, err = s.insert(it, "author", "", "", now)
	must(t, err)
	u, err = s.lookup("author")
	must(t, err)
	must(t, s.retireAccount(u, now, ""))
	drainDeletion(t, s, now)
	got, err := s.get(it.ID, "")
	must(t, err)
	if got.Status != "live" || !got.Anonymous() || got.Title != it.Title || got.Text != text {
		t.Fatal("account closure lost a long article")
	}
}

func TestDuplicateLinkSubmission(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	link := "https://example.test/article?a=1"
	hash, err := linkKey(link)
	must(t, err)
	story := &item{content: content{Title: "The original", URL: link}}
	_, err = s.insert(story, "david", hash, "", now)
	must(t, err)
	repost := func(name, byline string, expanded, suggest bool) {
		t.Helper()
		q := authorRequest(t, s, name, now+1)
		q.CSRF = token()
		q.r = httptest.NewRequest("POST", "/submit", nil)
		want := 303
		if expanded {
			q.r.Header.Set("X-Fragment", "story")
			want = 200 // An existing discussion, not a newly published draft.
		}
		must(t, q.post("/submit", url.Values{
			"title": {"A different title"}, "text": {"My draft"}, "byline": {byline},
			"url": {"https://EXAMPLE.test/article?utm_medium=feed&a=1#notes"},
		}))
		w := q.w.(*httptest.ResponseRecorder)
		if w.Code != want || w.Header().Get("Location") != story.Permalink() {
			t.Fatalf("duplicate returned %d %q", w.Code, w.Header().Get("Location"))
		}
		cookies := w.Result().Cookies()
		if len(cookies) != 1 || cookies[0].MaxAge != 60 || !cookies[0].HttpOnly {
			t.Fatal("expected a short-lived duplicate receipt")
		}
		q.r = httptest.NewRequest("GET", story.Permalink(), nil)
		q.r.AddCookie(cookies[0])
		q.w = httptest.NewRecorder()
		must(t, q.read(story.Permalink()))
		page := q.w.(*httptest.ResponseRecorder)
		body := page.Body.String()
		if !strings.Contains(body, "This link was already posted here.") ||
			strings.Contains(body, "Consider upvoting") != suggest ||
			!strings.Contains(body, `data-draft placeholder="Please use AI only for minor grammar corrections.">My draft</textarea>`) ||
			!strings.Contains(body, "Publish separately") ||
			strings.Contains(body, "Use my username instead") != (byline == "anonymous") {
			t.Fatal("missing duplicate notice, draft, or byline")
		}
		q.w = httptest.NewRecorder()
		must(t, q.read(story.Permalink()))
		if strings.Contains(q.w.(*httptest.ResponseRecorder).Body.String(), "My draft") {
			t.Fatal("receipt replayed a private draft")
		}
		if cleared := page.Result().Cookies(); len(cleared) != 1 || cleared[0].MaxAge >= 0 {
			t.Fatal("receipt must be cleared on arrival")
		}
	}
	repost("david", "named", false, false)
	repost("elena", "anonymous", true, true)
	balance(t, s, "david", 38)
	balance(t, s, "elena", 42)
	voted, err := redis.Bool(s.do("EXISTS", s.prefix+"i:"+num(story.ID)+":votes"))
	must(t, err)
	if voted {
		t.Fatal("self-submission or anonymous submission left a vote")
	}
	repost("elena", "named", false, true)
	repost("elena", "named", true, true)
	balance(t, s, "elena", 42)
	got, err := s.get(story.ID, "elena")
	must(t, err)
	if got.Vote != "" || got.pendingVote || got.Text != "" || got.Title != story.Title {
		t.Fatal("a duplicate changed the story or voted")
	}
	_, err = s.run(votes, "settle", now+61)
	must(t, err)
	balance(t, s, "david", 38)
	got, err = s.get(story.ID, "")
	must(t, err)
	if got.Score != 0 || got.Count != 0 {
		t.Fatal("duplicate posted or voted")
	}
	_, err = s.run(votes, "up", now+62, "elena", story.ID)
	must(t, err)
	repost("elena", "named", false, false)
	balance(t, s, "elena", 40)
}

func TestDuplicateLinkScopeAndWindow(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	hash, err := linkKey("https://example.test/")
	must(t, err)
	post := func(sub string, at int64, want string) *item {
		t.Helper()
		it := &item{Sub: sub, content: content{Title: "Link", URL: "https://example.test/"}}
		got, err := s.insert(it, "operator", hash, "", at)
		must(t, err)
		if got != want {
			t.Fatalf("in %q after %ds: got %q, want %q", sub, at-now, got, want)
		}
		return it
	}
	original := post("music", now, "live")
	// Reproduce a still-live, unscoped URL reservation from before the upgrade.
	_, err = s.do("DEL", s.prefix+"url:music:"+hash)
	must(t, err)
	_, err = s.do("SET", s.prefix+"url:"+hash, original.ID, "EX", 7*86400)
	must(t, err)
	home := post("", now+1, "live")
	post("music", now+86399, "duplicate:"+num(original.ID))
	post("music", now+86400, "live")
	post("", now+86400, "duplicate:"+num(home.ID))
	post("", now+86401, "live")
}

func TestDistinctLinkTargets(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	for _, pair := range [][2]string{
		{"app#/first", "app#/second"},
		{"news#!first", "news#!second"},
		{"page?id=one;lang=en", "page?id=two;lang=en"},
		{"search?q=%XX", "search"},
		{"path?a=1&b=2", "path?b=2&a=1"},
	} {
		first, second := "https://example.test/"+pair[0], "https://example.test/"+pair[1]
		hash, err := linkKey(first)
		must(t, err)
		other, err := linkKey(second)
		must(t, err)
		if hash == other {
			t.Fatalf("same key for %q and %q", first, second)
		}
		it := &item{content: content{Title: "Original", URL: first}}
		_, err = s.insert(it, "operator", hash, "", now)
		must(t, err)
		check := func() {
			t.Helper()
			result, err := s.runPublish(second, other, "lookup", now, "elena", "", other, "upvote")
			must(t, err)
			if result != "absent" {
				t.Fatalf("%q matched %q: %s", second, first, result)
			}
			balance(t, s, "elena", 42)
		}
		check()
		// During rollout, every pair above shares one old global key.
		_, err = s.do("DEL", s.prefix+"url::"+hash)
		must(t, err)
		_, err = s.do("SET", s.prefix+"url:"+legacyLinkKey(first), it.ID, "EX", 7*86400)
		must(t, err)
		check()
		result, err := s.runPublish(first, hash, "lookup", now, "elena", "", hash, "find")
		must(t, err)
		if result != "duplicate:"+num(it.ID) {
			t.Fatalf("lost original discussion for %q", first)
		}
	}
}

func TestDuplicateAfterMerge(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	link := "https://example.test/article"
	hash, err := linkKey(link)
	must(t, err)
	original := &item{content: content{Title: "First", URL: link}}
	_, err = s.insert(original, "david", hash, "", now)
	must(t, err)
	final := original
	for _, title := range []string{"Second", "Third"} {
		target := &item{content: content{Title: title, Text: "Destination"}}
		_, err = s.insert(target, "operator", "", "", now)
		must(t, err)
		_, err = s.run(moderate, "merge", now, "operator", final.ID, "", target.ID)
		must(t, err)
		must(t, s.finishModeration())
		final = target
	}
	submit := func() *httptest.ResponseRecorder {
		t.Helper()
		q := authorRequest(t, s, "elena", now+1)
		q.r = httptest.NewRequest("POST", "/submit", nil)
		must(t, q.post("/submit", url.Values{"byline": {"named"}, "url": {link},
			"title": {"A different title"}, "text": {"Keep my note"}}))
		balance(t, s, "elena", 42)
		return q.w.(*httptest.ResponseRecorder)
	}
	if w := submit(); w.Code != 303 || w.Header().Get("Location") != final.Permalink() {
		t.Fatal("expected a direct redirect to the last merge destination")
	}
	_, err = s.run(moderate, "remove", now, "operator", final.ID, "")
	must(t, err)
	w := submit()
	if w.Code != 400 || w.Header().Get("Location") != "" || !strings.Contains(w.Body.String(), "no longer available") ||
		!strings.Contains(w.Body.String(), "Keep my note") {
		t.Fatal("removed merge destination must leave the form intact")
	}
}

func TestLowBalanceLinkLookup(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	story := &item{content: content{Title: "Original", URL: "https://example.test/"}}
	hash, err := linkKey(story.URL)
	must(t, err)
	_, err = s.insert(story, "david", hash, "", now)
	must(t, err)
	setBalance := func(amount int) {
		t.Helper()
		_, err := s.do("HSET", s.prefix+"u:elena", "balance", amount)
		must(t, err)
	}
	find := func(mode, link string) *httptest.ResponseRecorder {
		t.Helper()
		q := authorRequest(t, s, "elena", now)
		q.r = httptest.NewRequest("POST", "/submit", nil)
		must(t, q.post("/submit", url.Values{"lookup": {mode}, "url": {link}, "text": {"My draft"}}))
		return q.w.(*httptest.ResponseRecorder)
	}
	for _, tc := range []struct {
		mode          string
		before, after int
	}{
		{"find", 0, 0}, {"find", 1, 1},
		{"find", 5, 5},   // Credit arrived after opening the free lookup form.
		{"upvote", 1, 1}, // Credit was spent in another tab.
		{"upvote", 2, 2},
	} {
		setBalance(tc.before)
		w := find(tc.mode, story.URL)
		if w.Code != 303 || w.Header().Get("Location") != story.Permalink() {
			t.Fatalf("%s with %d streetcred did not open the original", tc.mode, tc.before)
		}
		balance(t, s, "elena", int64(tc.after))
		got, err := s.get(story.ID, "elena")
		must(t, err)
		if got.pendingVote || got.Vote != "" {
			t.Fatal("lookup vote disagrees with charge")
		}
	}
	setBalance(5)
	w := find("find", "https://example.test/other")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "No one posted") || !strings.Contains(w.Body.String(), "My draft") {
		t.Fatal("a missing link should leave the draft in the submit form")
	}
	balance(t, s, "elena", 5)
	setBalance(0)
	w = find("find", "example.test/not-a-url")
	for _, want := range []string{"Enter a full HTTP", "My draft", "example.test/not-a-url", `name="lookup" value="find"`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Fatalf("invalid link lost %q", want)
		}
	}
	balance(t, s, "elena", 0)
}

// A named form can outlive the balance that enabled its Post button.
func TestDuplicateUsesLiveBalance(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	link := "https://example.test/one"
	hash, err := linkKey(link)
	must(t, err)
	story := &item{content: content{Title: "Original", URL: link}}
	_, err = s.insert(story, "david", hash, "", now)
	must(t, err)
	for _, tc := range []struct {
		name          string
		before, after int64
	}{
		{"alice", 0, 0}, {"bruno", 1, 1}, {"carol", 3, 3},
	} {
		q := authorRequest(t, s, tc.name, now+1)
		q.r = httptest.NewRequest("POST", "/submit", nil)
		_, err := s.do("HSET", s.prefix+"u:"+tc.name, "balance", tc.before)
		must(t, err)
		must(t, q.post("/submit", url.Values{"byline": {"named"}, "title": {"New title"}, "url": {link}}))
		if q.w.Header().Get("Location") != story.Permalink() {
			t.Fatal("balance change prevented redirect")
		}
		balance(t, s, tc.name, tc.after)
		got, err := s.get(story.ID, tc.name)
		must(t, err)
		if got.pendingVote || got.Vote != "" {
			t.Fatal("charged a different balance than the one in Redis")
		}
	}
}

func TestWritingModeReceipt(t *testing.T) {
	s := testStore(t)
	key := founder(t, s, "writer")
	q := authorRequest(t, s, "writer", time.Now().Unix())
	must(t, q.login("writer", key))
	cookie := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	p := &page{request: q}
	slot := p.DraftKey()
	p.Sub = "ai"
	if slot == p.DraftKey() {
		t.Fatal("draft key shared between communities")
	}
	for _, path := range []string{"/submit", "/anonymous", "/new"} {
		doc := getPage(t, q.app, path, 200, cookie).Body.String()
		if path != "/new" && !strings.Contains(doc, `placeholder="Please use AI only for minor grammar corrections."></textarea>`) {
			t.Fatalf("missing writing hint on %s", path)
		}
		if strings.Contains(doc, `data-draft-key="`+slot+`"`) != (path == "/submit") {
			t.Fatalf("incorrect draft access on %s", path)
		}
	}
	f := url.Values{"title": {"New text story"}, "text": {strings.Repeat("x", 5001)}, "byline": {"named"}, "price": {"4"}}
	path := "/submit"
	send := func(code int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("POST", q.origin+path, strings.NewReader(f.Encode()))
		r.AddCookie(cookie)
		r.Header.Set("Origin", q.origin)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("X-Fragment", "story")
		w := httptest.NewRecorder()
		q.app.ServeHTTP(w, r)
		if w.Code != code || (code >= 400 && w.Header().Get("Location") != "") {
			t.Fatalf("got %d, want %d", w.Code, code)
		}
		return w
	}
	send(403)
	f.Set("csrf", q.sign("form", cookie.Value, ""))
	if w := send(400); !strings.Contains(w.Body.String(), "6 streetcred") || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain") {
		t.Fatal("client needs a readable error, without a successful publication receipt")
	}
	balance(t, s, "writer", 4096)
	f.Set("price", "6")
	w := send(201)
	if w.Header().Get("Location") != "/item/1/new_text_story" || w.Body.Len() != 0 {
		t.Fatal("acknowledge a successful insert with only its permalink")
	}
	balance(t, s, "writer", 4090)

	path = "/edit"
	p.Sub, p.View, p.Target = "", "edit", &item{ID: 1}
	editSlot := p.DraftKey()
	p.Target.ID++
	if editSlot == slot || editSlot == p.DraftKey() {
		t.Fatal("an edit must have its own draft per story")
	}
	doc := getPage(t, q.app, "/edit?id=1", 200, cookie).Body.String()
	if !strings.Contains(doc, `data-draft-key="`+editSlot+`"`) || !strings.Contains(doc, "Review changes") ||
		!strings.Contains(doc, "Expand editor") || strings.Contains(doc, `name="byline"`) {
		t.Fatal("edits need the full editor and must preserve the byline")
	}
	f = url.Values{"csrf": {f.Get("csrf")}, "id": {"1"}, "version": {"0"}, "title": {"Updated story"},
		"text": {strings.Repeat("x", 20001)}, "price": {"0"}}
	if w := send(400); !strings.Contains(w.Body.String(), "2 extra streetcred") {
		t.Fatal("confirm the extra charge before saving")
	}
	f.Set("price", "2")
	if w := send(204); w.Header().Get("Location") != "/item/1/updated_story" || w.Body.Len() != 0 {
		t.Fatal("acknowledge a successful edit with only its permalink")
	}
	f.Set("title", "An older draft")
	send(400)
	balance(t, s, "writer", 4088)
}

func TestCommentPublicationReceipt(t *testing.T) {
	s := testStore(t)
	key := founder(t, s, "writer")
	q := authorRequest(t, s, "writer", time.Now().Unix())
	must(t, q.login("writer", key))
	cookie := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	story := &item{content: content{Title: "Test post", Text: "What do you think?"}}
	_, err := s.insert(story, "writer", "", "", q.Now)
	must(t, err)
	p := &page{request: q, View: "thread"}
	keyAttr := `data-comments="` + p.CommentDraftKey() + `"`
	for _, path := range []string{story.Permalink(), "/anonymous/comment?parent=1", "/submit"} {
		doc := getPage(t, q.app, path, 200, cookie).Body.String()
		if strings.Contains(doc, keyAttr) != (path == story.Permalink()) {
			t.Fatalf("unexpected comment draft access on %s", path)
		}
	}
	p.User.Serial++
	if keyAttr == `data-comments="`+p.CommentDraftKey()+`"` {
		t.Fatal("account generations share comment drafts")
	}
	p.User.Serial--
	send := func(path string, f url.Values, enhanced bool) *httptest.ResponseRecorder {
		t.Helper()
		f.Set("csrf", q.sign("form", cookie.Value, ""))
		r := httptest.NewRequest("POST", q.origin+path, strings.NewReader(f.Encode()))
		r.AddCookie(cookie)
		r.Header.Set("Origin", q.origin)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if enhanced {
			r.Header.Set("X-Fragment", "comment")
			if path == "/submit" {
				r.Header.Set("X-Fragment", "story")
			}
			r.Header.Set("X-Publication-Key", "this-form")
		}
		w := httptest.NewRecorder()
		q.app.ServeHTTP(w, r)
		return w
	}
	f := url.Values{"root": {"1"}, "parent": {"1"}, "text": {"Test comment"}, "comment_policy": {"1"}}
	if w := send("/comment", f, true); w.Code != 400 || w.Header().Get("Location") != "" || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain") {
		t.Fatal("expected an inline error and no receipt without a byline", w.Code)
	}
	f.Set("byline", "named")
	if w := send("/comment", f, true); w.Code != 201 || w.Header().Get("Location") != "/item/1#c2" || w.Body.Len() != 0 {
		t.Fatal("missing comment receipt", w.Code, w.Header().Get("Location"))
	}
	if w := send("/edit", url.Values{"id": {"2"}, "version": {"0"}, "text": {"Revised comment"}}, true); w.Code != 204 || w.Header().Get("Location") != "/edit?id=2&saved=1" {
		t.Fatal("missing edit receipt", w.Code, w.Body.String(), w.Header().Get("Location"))
	}
	f.Set("parent", "2")
	f.Set("text", "A reply")
	if w := send("/comment", f, false); w.Code != 303 || w.Header().Get("Location") != "/item/1#c3" {
		t.Fatal("a native reply must still redirect", w.Code)
	}
	// A browser may retry after the server commits but loses the response.
	// Founders have no cooldown to mask an accidental second payment.
	for _, tc := range []struct {
		path, location string
		body           url.Values
	}{
		{"/comment", "/item/1#c4", f},
		{"/comment", "/item/1#c7", url.Values{"root": {"1"}, "parent": {"2"}, "text": {"A reply"}, "byline": {"anonymous"}}},
		{"/submit", "/item/10/new_link", url.Values{"title": {"New link"}, "url": {"https://example.org/a"}, "byline": {"named"}}},
	} {
		for range 3 {
			w := send(tc.path, tc.body, true)
			if w.Code != 201 || w.Header().Get("Location") != tc.location {
				t.Fatal("retry lost the original receipt", w.Code, w.Header().Get("Location"), w.Body.String())
			}
		}
	}
	balance(t, s, "writer", 4096-4-1-1-1-12-4)
	checkBodyGone(t, s, &item{Root: 1, ID: 5})
	checkBodyGone(t, s, &item{Root: 12, ID: 12})
}
