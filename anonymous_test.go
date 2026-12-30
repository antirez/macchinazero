package main

import (
	"maps"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func TestAnonymousByline(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	q := authorRequest(t, s, "writer", now)
	story := &item{content: content{Title: "Story"}}
	_, err := s.insert(story, "writer", "", "", now)
	must(t, err)
	comment := &item{Root: story.ID, Parent: story.ID, Author: "ghost-d7f25654db", content: content{Text: "First"}}
	_, err = s.insert(comment, "writer", "", "", now)
	must(t, err)
	reply := &item{Root: story.ID, Parent: comment.ID, content: content{Text: "Second"}}
	_, err = s.insert(reply, "writer", "", "", now)
	must(t, err)
	const name = "anonymous-d7f25654db"
	for _, path := range []string{story.Permalink(), "/comments", "/comments/rss", "/anonymous/comment?parent=" + num(comment.ID)} {
		body := getPage(t, q.app, path, 200, nil).Body.String()
		if strings.Contains(body, comment.Author) || !strings.Contains(body, name) || strings.Contains(body, "/u/"+name) {
			t.Fatalf("wrong anonymous byline on %s", path)
		}
		if path == story.Permalink() && !strings.Contains(body, "In reply to "+name) {
			t.Fatal("wrong parent byline")
		}
	}
}

func TestDirectAnonymousReply(t *testing.T) {
	s, now, key := moderatorFixture(t)
	story := &item{Sub: "music", content: content{Title: "The story"}}
	_, err := s.insert(story, "alice", "", "", now)
	must(t, err)
	parent := &item{Root: story.ID, Parent: story.ID, content: content{Text: "Parent"}}
	_, err = s.insert(parent, "bruno", "", "", now)
	must(t, err)

	q := authorRequest(t, s, "elena", now)
	must(t, q.login("elena", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	if !strings.Contains(getPage(t, q.app, "/submit", 200, session).Body.String(), `Post anonymously</span> <span class="price">12</span> <img class="coin"`) {
		t.Fatal("missing anonymous story option")
	}
	body := getPage(t, q.app, story.Permalink(), 200, session).Body.String()
	if strings.Count(body, `name="byline" value="anonymous"`) != 2 || strings.Contains(body, "/pass") {
		t.Fatal("expected a direct option for the story and reply")
	}
	form := url.Values{
		"root": {num(story.ID)}, "parent": {num(parent.ID)}, "text": {"A quiet reply"},
		"csrf": {q.CSRF}, "byline": {"anonymous"},
	}
	post := func(want int) string {
		t.Helper()
		r := httptest.NewRequest("POST", q.origin+"/comment", strings.NewReader(form.Encode()))
		r.Header.Set("Origin", q.origin)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(session)
		w := httptest.NewRecorder()
		q.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("got %d, want %d", w.Code, want)
		}
		return w.Header().Get("Location")
	}
	form.Set("csrf", "wrong")
	post(403)
	form.Set("csrf", q.CSRF)
	for _, values := range [][]string{nil, {""}, {"other"}, {"anonymous", "named"}} {
		form["byline"] = values
		post(400)
	}
	form.Set("byline", "anonymous")
	form.Set("pass", "")
	post(400)
	form.Del("pass")
	balance(t, s, "elena", q.User.Balance)
	location := post(303)
	_, id, _ := strings.Cut(location, "#c")
	reply, err := s.get(number(id), "bruno")
	must(t, err)
	if !reply.Anonymous() || reply.Parent != parent.ID || !reply.Unread || reply.Sub != story.Sub || reply.Text != form.Get("text") {
		t.Fatal("wrong byline, thread or parent alert")
	}
	form.Set("comment_policy", "1")
	form.Set("byline", "named")
	post(429) // Both modes share a cooldown.
	_, err = s.do("DEL", s.prefix+"cool:comment:elena")
	must(t, err)
	form.Set("parent", num(story.ID))
	form.Set("byline", "anonymous")
	_, id, _ = strings.Cut(post(303), "#c")
	second, err := s.get(number(id), "elena")
	must(t, err)
	if !second.Anonymous() || second.Author == reply.Author || second.Parent != story.ID {
		t.Fatal("expected a fresh anonymous top-level comment")
	}
	balance(t, s, "elena", q.User.Balance-24)
	checkSpent(t, s, "elena", 0, false)
	for _, row := range history(t, q)[:2] {
		if row.Reason != "Posted anonymously" || row.Link != "" || row.Label != "" || row.Amount != -12 || !row.DayOnly || row.Time%86400 != 0 {
			t.Fatal("incorrect or identifying anonymous receipt")
		}
	}
	member, err := s.lookup("elena")
	must(t, err)
	if member.Accepted != 0 || member.Stories != 0 {
		t.Fatal("anonymous posts changed public profile counts")
	}
	for _, path := range []string{"/u/elena", "/u/elena?show=comments"} {
		if strings.Contains(getPage(t, q.app, path, 200, nil).Body.String(), reply.Text) {
			t.Fatal("anonymous posts appeared on public profile", path)
		}
	}
}

// A stale page in a second tab must not publish by name or overdraw the
// account. A story and comment have independent cooldowns.
func TestAnonymousLastCredits(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	story := &item{content: content{Title: "Story"}}
	_, err := s.insert(story, "alice", "", "", now)
	must(t, err)
	name := "elena"
	setBalance := func(n int) {
		_, err := s.do("HSET", s.prefix+"u:"+name, "balance", n)
		must(t, err)
	}
	setBalance(11)
	_, err = s.insert(&item{Author: "ghost-abc", content: content{Title: "Too expensive"}}, name, "", "", now)
	refused(t, err)
	balance(t, s, name, 11)
	setBalance(12)
	done := make(chan error, 2)
	for _, it := range []*item{
		{Author: "ghost-abc", content: content{Title: "Story"}},
		{Author: "ghost-def", Root: story.ID, Parent: story.ID, content: content{Text: "Comment"}},
	} {
		go func() {
			_, err := s.insert(it, name, "", "", now)
			done <- err
		}()
	}
	first, second := <-done, <-done
	if first != nil {
		first, second = second, first
	}
	must(t, first)
	refused(t, second)
	balance(t, s, name, 0)
	checkSpent(t, s, name, 0, false)
	n, err := redis.Int(s.do("GET", s.prefix+"published"))
	must(t, err)
	if n != 2 {
		t.Fatalf("expected the original story and one anonymous post, got %d items", n)
	}
}

func TestOutstandingPassWithSession(t *testing.T) {
	s, now, key := moderatorFixture(t)
	story := &item{Sub: "music", content: content{Title: "The story"}}
	_, err := s.insert(story, "alice", "", "", now)
	must(t, err)
	parent := &item{Root: story.ID, Parent: story.ID, content: content{Text: "Parent comment"}}
	_, err = s.insert(parent, "bruno", "", "", now)
	must(t, err)

	q := authorRequest(t, s, "elena", now)
	before := q.User.Balance
	must(t, q.login("elena", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	// Simulate a pass issued before direct posting replaced purchases.
	pass := s.issue("pass", "", now/86400*86400)
	p := &page{request: q}
	must(t, p.decodeTransactions([]string{"1:" + num(now) + ":-12:30:pass:"}))
	if p.Transactions[0].Link != "/anonymous" {
		t.Fatal("missing redemption link for a previous purchase")
	}
	getPage(t, q.app, "/pass", 404, session)
	refused(t, q.post("/pass", nil))
	purchased, err := redis.StringMap(s.do("HGETALL", s.prefix+"u:elena"))
	must(t, err)

	// Even with the buyer's session cookie present, this form must use
	// the guest nonce and must not load account data.
	path := "/anonymous/comment"
	page := getPage(t, q.app, path+"?parent="+num(parent.ID), 200, session)
	guest := page.Result().Cookies()[0]
	form := url.Values{
		"root": {num(story.ID)}, "parent": {num(parent.ID)}, "text": {"A quiet reply"},
		"pass": {pass}, "csrf": {s.sign("form", guest.Value, "")},
	}
	body := page.Body.String()
	if guest.Name != q.cookieName("guest") || !strings.Contains(body, form.Get("csrf")) ||
		strings.Contains(body, "elena") || !strings.Contains(body, "Replying to bruno") ||
		!strings.Contains(body, `action="/anonymous/comment"`) {
		t.Fatal("wrong session or reply context on anonymous form")
	}
	post := func(want int) string {
		t.Helper()
		r := httptest.NewRequest("POST", q.origin+path, strings.NewReader(form.Encode()))
		r.Header.Set("Origin", q.origin)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(session)
		r.AddCookie(guest)
		w := httptest.NewRecorder()
		q.ServeHTTP(w, r)
		if w.Code != want || strings.Contains(w.Body.String(), pass) {
			t.Fatalf("unexpected anonymous response (%d)", w.Code)
		}
		if want == 400 && !strings.Contains(w.Body.String(), form.Get("text")+"</textarea>") {
			t.Fatal("invalid pass discarded the draft")
		}
		return w.Header().Get("Location")
	}
	refused(t, q.post("/comment", form))
	for _, invalid := range []string{"", pass + "x", s.issue("pass", "", now-31*86400)} {
		form.Set("pass", invalid)
		post(400)
	}
	form.Set("pass", pass)
	location := post(303)
	post(400)
	_, id, _ := strings.Cut(location, "#c")
	reply, err := s.get(number(id), "bruno")
	must(t, err)
	if !reply.Anonymous() || reply.Parent != parent.ID || reply.Sub != story.Sub ||
		!reply.Unread || reply.Link() != location || reply.Text != form.Get("text") {
		t.Fatal("anonymous reply lost its byline, destination or alert")
	}
	balance(t, s, "elena", before)
	checkSpent(t, s, "elena", 0, false)
	redeemed, err := redis.StringMap(s.do("HGETALL", s.prefix+"u:elena"))
	must(t, err)
	if !maps.Equal(purchased, redeemed) {
		t.Fatal("redeeming a pass changed the buyer's account")
	}
	fields, err := redis.Strings(s.do("HGETALL", s.prefix+"i:"+id))
	must(t, err)
	for _, secret := range []string{"elena", pass, digest(pass), session.Value} {
		if strings.Contains(strings.Join(fields, " "), secret) {
			t.Fatal("anonymous comment stored buyer or pass data")
		}
	}
	for _, path := range []string{"/u/elena", "/u/elena?show=comments"} {
		if strings.Contains(getPage(t, q.app, path, 200, session).Body.String(), reply.Text) {
			t.Fatal("anonymous reply leaked into buyer's profile", path)
		}
	}
	must(t, s.upgrade(activityUpgrade))
	linked, err := redis.String(s.do("ZSCORE", s.prefix+"activity:elena", reply.ID))
	if err != redis.ErrNil || linked != "" {
		t.Fatal("anonymous reply linked to buyer in My comments")
	}
	// A real member can respond to or vote for the alias, but neither
	// operation may create a ghost account or a ghost inbox.
	_, err = s.insert(&item{Root: story.ID, Parent: reply.ID, content: content{Text: "Thanks"}}, "operator", "", "", now)
	must(t, err)
	_, err = s.run(votes, "up", now, "bruno", reply.ID)
	must(t, err)
	_, err = s.run(votes, "settle", now+61)
	must(t, err)
	for _, prefix := range []string{"u:", "by:", "by-comments:", "activity:", "alerts:", "replies:", "direct:"} {
		exists, err := redis.Bool(s.do("EXISTS", s.prefix+prefix+reply.Author))
		must(t, err)
		if exists {
			t.Fatalf("created ghost data for %s", prefix)
		}
	}
	_, err = s.run(moderate, "remove", now+62, "operator", reply.ID, "music")
	must(t, err)
	getPage(t, q.app, path+"?parent="+id, 404, nil)
}

func TestAnonymousPassScope(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "author")
	q := authorRequest(t, s, "author", now)
	story := &item{content: content{Title: "Story"}}
	_, err := s.insert(story, "author", "", "", now-14*86400)
	must(t, err)
	getPage(t, q.app, "/anonymous/comment?parent="+num(story.ID), 400, nil)
	comment := func(pass string, parent int64) error {
		_, err := s.insert(&item{Root: story.ID, Parent: parent, Author: "ghost-abc",
			content: content{Text: "A comment"}}, "", "", pass, now)
		return err
	}
	pass := digest(token())
	refused(t, comment(pass, story.ID))
	_, err = s.do("HSET", s.prefix+"pins", "top", story.ID)
	must(t, err)
	getPage(t, q.app, "/anonymous/comment?parent="+num(story.ID), 200, nil)
	refused(t, comment(pass, 999))
	must(t, comment(pass, story.ID))
	publishStory := func(pass string) error {
		_, err := s.insert(&item{Author: "ghost-def", content: content{Title: "Other story"}}, "", "", pass, now)
		return err
	}
	refused(t, publishStory(pass))
	other := digest(token())
	must(t, publishStory(other))
	refused(t, comment(other, story.ID))
}
