package main

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func TestStoryPolicyBoundary(t *testing.T) {
	s := testStore(t)
	at := time.Now().Unix() - deleteWindow - 10
	key := founder(t, s, "writer")
	founder(t, s, "reader")
	link := "https://example.org/stories"
	hash, err := linkKey(link)
	must(t, err)
	it := &item{content: content{Title: "Original", URL: link, Text: "Old body"}}
	_, err = s.insert(it, "writer", hash, "", at)
	must(t, err)
	q := authorRequest(t, s, "writer", at+20)
	must(t, q.post("/edit", url.Values{"id": {"1"}, "version": {"0"}, "title": {"Revised title"}, "text": {"Public body"}}))
	_, err = s.insert(&item{Root: 1, Parent: 1, content: content{Text: "A public reply"}}, "reader", "", "", at+60)
	must(t, err)
	_, err = s.run(votes, "up", at+70, "reader", 1)
	must(t, err)
	_, err = s.run(votes, "settle", at+131)
	must(t, err)
	form := url.Values{"id": {"1"}, "version": {"1"}, "confirm": {"anonymize"}}
	q.Now = at + deleteWindow - 1
	p := &page{request: q}
	refused(t, p.authorForm("/anonymize", "1"))
	refused(t, q.post("/anonymize", form))
	refused(t, q.post("/delete", url.Values{"id": {"1"}, "version": {"1"}, "confirm": {"yes"}}))
	q.Now++
	must(t, p.authorForm("/anonymize", "1"))
	refused(t, p.authorForm("/delete", "1"))
	refused(t, authorRequest(t, s, "reader", q.Now).post("/anonymize", form))
	form.Set("version", "0")
	refused(t, q.post("/anonymize", form))
	form.Set("version", "1")
	q.w = httptest.NewRecorder()
	must(t, q.login("writer", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	path := p.Target.Permalink()
	body := getPage(t, q.app, path, 200, session).Body.String()
	if !strings.Contains(body, "/anonymize?id=1") || strings.Contains(body, "/delete?id=1") || strings.Contains(body, "Accept and continue") {
		t.Fatal("wrong controls for an existing member")
	}
	if !strings.Contains(getPage(t, q.app, "/anonymize?id=1", 200, session).Body.String(), "Revised title") {
		t.Fatal("confirmation does not identify the story")
	}
	getPage(t, q.app, path, 200, nil)
	before, err := s.lookup("writer")
	must(t, err)
	q.w = httptest.NewRecorder()
	must(t, q.post("/anonymize", form))
	if q.w.Header().Get("Location") != path {
		t.Fatal("lost canonical URL")
	}
	refused(t, q.post("/anonymize", form))
	must(t, s.finishModeration())
	got, err := s.get(1, "")
	must(t, err)
	if !got.Anonymous() || got.Status != "live" || got.Title != "Revised title" || got.URL != link || got.Text != "Public body" || got.Score != 1 || got.Count != 1 || got.Time != at {
		t.Fatalf("changed story: %+v", got)
	}
	body = getPage(t, q.app, path, 200, nil).Body.String()
	if !strings.Contains(body, got.Byline()) || !strings.Contains(body, "A public reply") || strings.Contains(body, "/u/writer") {
		t.Fatal("cached thread lost reply or exposed author")
	}
	after, err := s.lookup("writer")
	must(t, err)
	if after.Stories != 0 || after.Accepted != 0 || before.Spent != after.Spent || before.Balance != after.Balance {
		t.Fatal("wrong cost or profile counts")
	}
	for _, k := range []string{"by:writer", "by-stories:writer", "replies:writer"} {
		n, err := redis.Int(s.do("ZCARD", s.prefix+k))
		must(t, err)
		if n != 0 {
			t.Fatal("stale personal index", k)
		}
	}
	q.w = httptest.NewRecorder()
	must(t, q.exportAccount(url.Values{"key": {key}}))
	export := q.w.(*httptest.ResponseRecorder).Body.String()
	if strings.Contains(export, "Revised title") || strings.Contains(export, "Public body") || !strings.Contains(export, "[anonymous]") {
		t.Fatal("story link survived in export")
	}
}

func TestStoryPolicyClosure(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	key := founder(t, s, "writer")
	founder(t, s, "reader")
	q := authorRequest(t, s, "writer", now-60)
	link := "https://example.org/page"
	hash, err := linkKey(link)
	must(t, err)
	_, err = s.insert(&item{content: content{Title: "Original", URL: link, Text: "Original body"}}, "writer", hash, "", now-100)
	must(t, err)
	must(t, q.post("/edit", url.Values{"id": {"1"}, "version": {"0"}, "title": {"Retained title"}, "text": {"Current body"}}))
	_, err = s.insert(&item{Root: 1, Parent: 1, content: content{Text: "Retained comment"}}, "writer", "", "", now-55)
	must(t, err)
	_, err = s.run(moderate, "pin", now-50, "reader", 1, "top", 0, 1)
	must(t, err)
	q.w = httptest.NewRecorder()
	must(t, q.login("writer", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	if !strings.Contains(getPage(t, q.app, "/account/delete", 200, session).Body.String(), "stories will stay online") {
		t.Fatal("missing account closure warning")
	}
	const path = "/item/1/retained_title"
	getPage(t, q.app, path, 200, nil)
	u, err := s.lookup("writer")
	must(t, err)
	must(t, s.retireAccount(u, now, ""))
	var alias string
	for i := 0; i < 2; i++ {
		got, err := s.get(1, "")
		must(t, err)
		child, err := s.get(2, "")
		must(t, err)
		if got.Status != "live" || !got.Anonymous() || got.URL != link || got.Text != "Current body" || got.Title != "Retained title" ||
			!child.Anonymous() || child.Author == got.Author || child.Text != "Retained comment" || (i == 1 && alias != got.Author) {
			t.Fatalf("incorrect byline or story at step %d: %+v", i, got)
		}
		alias = got.Author
		body := getPage(t, q.app, path, 200, nil).Body.String()
		if !strings.Contains(body, got.Byline()) || strings.Contains(body, "/u/writer") {
			t.Fatal("stale guest thread")
		}
		_, err = s.insert(&item{Root: 1, Parent: 1, content: content{Text: "Still open"}}, "reader", "", "", now+int64(i*100))
		must(t, err)
		if i == 0 {
			_, err = s.run(votes, "up", now, "reader", 1)
			must(t, err)
			_, err = s.run(votes, "settle", now+61)
			must(t, err)
			drainDeletion(t, s, now+62)
			must(t, s.finishModeration())
		}
	}
	for _, k := range []string{"u:writer", "replies:writer", "transactions:writer", "erase:writer"} {
		present, err := redis.Bool(s.do("EXISTS", s.prefix+k))
		must(t, err)
		if present {
			t.Fatal("recreated former member data", k)
		}
	}
	for _, k := range []string{"new", "top", "word:retained", "domain:example.org"} {
		_, err := redis.Float64(s.do("ZSCORE", s.prefix+k, 1))
		must(t, err)
	}
	pin, err := redis.Int(s.do("HGET", s.prefix+"pins", "top"))
	must(t, err)
	n, err := redis.Int(s.do("ZCARD", s.prefix+"responses:1"))
	must(t, err)
	if pin != 1 || n != 3 {
		t.Fatal("lost pin or subscriber responses")
	}
}

func TestRestoreStoryPolicy(t *testing.T) {
	live, snapshot := testStore(t), testStore(t)
	if _, err := snapshot.do("SCAN", 0); err != nil && strings.Contains(err.Error(), "NOPERM") {
		t.Skip("offline restore only")
	}
	snapshot.secret = live.secret
	now := time.Now().Unix()
	for _, s := range []*store{live, snapshot} {
		founder(t, s, "writer")
		founder(t, s, "other")
		for i, title := range []string{"Detached", "Deleted", "Retained"} {
			who, at := "writer", now-2000+int64(i*700)
			if i == 0 {
				who, at = "other", now-deleteWindow
			}
			_, err := s.insert(&item{content: content{Title: title, Text: title}}, who, "", "", at)
			must(t, err)
		}
	}
	// The snapshot predates acceptance. Only the retirement journal knows
	// which policy applied when the writer closed the account.
	_, err := snapshot.do("HDEL", snapshot.prefix+"u:writer", "comment_choice_v1")
	must(t, err)
	must(t, authorRequest(t, live, "other", now).post("/anonymize", url.Values{"id": {"1"}, "version": {"0"}, "confirm": {"anonymize"}}))
	q := authorRequest(t, live, "writer", now)
	must(t, q.post("/delete", url.Values{"id": {"2"}, "version": {"0"}, "confirm": {"yes"}}))
	must(t, live.retireAccount(q.User, now, ""))
	ids, err := redis.Strings(live.do("ZRANGE", live.prefix+"retired", 0, -1))
	must(t, err)
	journal := live.sign("retirement-site", "", "") + "\n" + strings.Join(ids, "\n") + "\n"
	for range 2 {
		must(t, snapshot.replayRetirements(strings.NewReader(journal)))
		for i, title := range []string{"Detached", "", "Retained"} {
			it, err := snapshot.get(int64(i+1), "")
			must(t, err)
			if title == "" {
				if it.Status != "deleted" {
					t.Fatal("resurrected a deleted story")
				}
				checkBodyGone(t, snapshot, it)
			} else if !it.Anonymous() || it.Status != "live" || it.Title != title || it.Text != title {
				t.Fatalf("lost story or byline on replay: %+v", it)
			}
		}
	}
}

// A backup may predate a request made under the old deletion promise.
// Even an account marked accepted-v2 had its stories erased at that time.
func TestRestoreEarlierStoryErasure(t *testing.T) {
	s := testStore(t)
	if _, err := s.do("SCAN", 0); err != nil && strings.Contains(err.Error(), "NOPERM") {
		t.Skip("offline restore only")
	}
	now := time.Now().Unix()
	founder(t, s, "writer")
	founder(t, s, "reader")
	root := &item{content: content{Title: "Erased title", Text: "Erased body"}}
	_, err := s.insert(root, "writer", "", "", now)
	must(t, err)
	_, err = s.insert(&item{Root: 1, Parent: 1, content: content{Text: "Surviving reply"}}, "reader", "", "", now)
	must(t, err)
	journal := strings.Join([]string{s.sign("retirement-site", "", ""), s.extendedID("writer"), s.retiredID("writer")}, "\n")
	must(t, s.replayRetirements(strings.NewReader(journal)))
	checkBodyGone(t, s, root)
	q := authorRequest(t, s, "reader", now)
	getPage(t, q.app, "/card"+root.Link()+".png", 404, nil)
	if w := getPage(t, q.app, root.Permalink(), 302, nil); w.Header().Get("Location") != root.Link() {
		t.Fatal("old story address retained")
	}
	html := getPage(t, q.app, root.Link(), 200, nil).Body.String()
	head, _, _ := strings.Cut(html, "</head>")
	if !strings.Contains(head, `name="robots" content="noindex"`) || strings.Contains(head, "og:") || strings.Contains(head, "ld+json") {
		t.Fatal("erased story still advertises a public preview")
	}
	if strings.Contains(html, "Erased") || !strings.Contains(html, "Discussion of a deleted story") || !strings.Contains(html, "Surviving reply") {
		t.Fatal("lost reply or restored erased content")
	}
	readRSS(t, q.app, "/rss", 0)
}
