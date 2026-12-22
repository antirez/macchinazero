package main

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func earlierComment(t *testing.T, s *store, it *item) {
	t.Helper()
	_, err := s.do("HDEL", s.prefix+"i:"+num(it.ID), "archive")
	must(t, err)
}

func policyThread(t *testing.T, s *store, now int64) string {
	t.Helper()
	key := legacyFounder(t, s, "writer")
	founder(t, s, "reader")
	founder(t, s, "other")
	for i, it := range []*item{
		{content: content{Title: "Policy test"}},
		{Root: 1, Parent: 1, content: content{Text: "Earlier"}},
		{Root: 1, Parent: 2, content: content{Text: "New post"}},
		{Root: 1, Parent: 3, content: content{Text: "Surviving child"}},
	} {
		_, err := s.insert(it, []string{"reader", "writer", "writer", "other"}[i], "", "", now+int64(i*120))
		must(t, err)
		if i == 1 {
			earlierComment(t, s, it)
		}
	}
	return key
}

func TestCommentPolicyBoundary(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix() - commentDeleteWindow - 240
	key := policyThread(t, s, now)
	q := authorRequest(t, s, "writer", now+240)
	stale := url.Values{"root": {"1"}, "parent": {"1"}, "byline": {"named"}, "text": {"Stale client"}}
	refused(t, q.post("/comment", stale))
	must(t, q.post("/edit", url.Values{"id": {"3"}, "version": {"0"}, "text": {"Revised text"}}))
	_, err := s.run(votes, "love", q.Now, "reader", 3)
	must(t, err)
	_, err = s.run(votes, "up", q.Now, "reader", 3)
	must(t, err)
	_, err = s.run(votes, "settle", q.Now+61)
	must(t, err)
	q.Now += commentDeleteWindow - 1
	form := url.Values{"id": {"3"}, "version": {"1"}, "confirm": {"anonymize"}}
	p := &page{request: q}
	refused(t, p.authorForm("/anonymize", "3"))
	refused(t, q.post("/anonymize", form))
	must(t, p.authorForm("/delete", "3"))
	q.Now++
	refused(t, p.authorForm("/delete", "3"))
	refused(t, q.post("/delete", url.Values{"id": {"3"}, "version": {"1"}, "confirm": {"yes"}}))
	must(t, p.authorForm("/delete", "2"))
	must(t, p.authorForm("/anonymize", "3"))
	refused(t, authorRequest(t, s, "other", q.Now).post("/anonymize", form))
	refused(t, authorRequest(t, s, "reader", q.Now).post("/anonymize", url.Values{"id": {"1"}, "version": {"0"}, "confirm": {"anonymize"}}))
	form.Set("version", "0")
	refused(t, q.post("/anonymize", form))
	form.Set("version", "1")
	form.Set("confirm", "yes")
	refused(t, q.post("/anonymize", form))
	form.Set("confirm", "anonymize")
	before, err := s.lookup("writer")
	must(t, err)
	thread := "/item/1/policy_test"
	getPage(t, q.app, thread, 200, nil)
	must(t, q.post("/anonymize", form))
	refused(t, q.post("/anonymize", form))
	must(t, s.finishModeration())
	d, keyName, slot := s.location(p.Target)
	c := d.pool.Get()
	_, originalErr := redis.Bytes(c.Do(d.get, keyName, slot))
	c.Close()
	if originalErr != redis.ErrNil {
		t.Fatalf("unredacted original survived: %v", originalErr)
	}
	got, err := s.get(3, "reader")
	must(t, err)
	if !got.Anonymous() || got.Status != "live" || got.Score != 1 || got.Reaction != "love" || got.Parent != 2 || got.Text != "Revised text" || got.Time != now+240 {
		t.Fatalf("detached comment: %+v", got)
	}
	if !strings.Contains(getPage(t, q.app, thread, 200, nil).Body.String(), got.Byline()) {
		t.Fatal("stale author on cached thread")
	}
	after, err := s.lookup("writer")
	must(t, err)
	if after.Accepted != before.Accepted-1 || after.Balance != before.Balance || after.Spent != before.Spent {
		t.Fatal("incorrect counts or cost")
	}
	for _, k := range []string{"by:writer", "by-comments:writer", "activity:writer", "direct:writer", "replies:writer", "alerts:writer", "answers:3"} {
		id := 3
		if strings.Contains(k, "replies") || strings.Contains(k, "direct") || strings.Contains(k, "alerts") || k == "answers:3" {
			id = 4
		}
		if _, err := redis.String(s.do("ZSCORE", s.prefix+k, id)); err != redis.ErrNil {
			t.Fatalf("stale %s: %v", k, err)
		}
	}
	q.w = httptest.NewRecorder()
	must(t, q.exportAccount(url.Values{"key": {key}}))
	export := q.w.(*httptest.ResponseRecorder).Body.String()
	if strings.Contains(export, "Revised text") || strings.Contains(export, "#c3") || !strings.Contains(export, "Earlier") || strings.Count(export, "[anonymous]") != 2 {
		t.Fatal("export still links to comment or lost unrelated data")
	}
	_, err = s.run(votes, "up", q.Now, "other", 3)
	must(t, err)
	_, err = s.run(votes, "settle", q.Now+61)
	must(t, err)
	balance(t, s, "writer", before.Balance)
}

func TestCommentPolicyRetirement(t *testing.T) {
	for _, choice := range []string{"skip", "keep", "extend", "accepted", "pending"} {
		t.Run(choice, func(t *testing.T) {
			s := testStore(t)
			now := time.Now().Unix()
			policyThread(t, s, now-480)
			q := authorRequest(t, s, "writer", now)
			switch choice {
			case "keep", "extend":
				_, err := s.do("HSET", s.prefix+"u:writer", "comment_choice_v1", choice)
				must(t, err)
			case "accepted":
				must(t, q.post("/account/comments", url.Values{"accept": {"v2"}}))
				refused(t, s.retireAccount(q.User, now, ""))
			}
			u, err := s.lookup("writer")
			must(t, err)
			must(t, s.retireAccount(u, now, ""))
			if choice == "pending" {
				_, err = s.do("HDEL", s.prefix+"erase:writer", "comments")
				must(t, err)
			}
			drainDeletion(t, s, now)
			var last string
			for _, id := range []int64{2, 3, 4} {
				got, err := s.get(id, "")
				must(t, err)
				if id == 4 {
					if got.Parent != 3 || got.Text != "Surviving child" {
						t.Fatal("lost reply")
					}
				} else if choice == "pending" || id == 2 && choice != "extend" && choice != "accepted" {
					if got.Status != "deleted" || got.Author != "" {
						t.Fatal("earlier promise broken")
					}
					checkBodyGone(t, s, got)
				} else if got.Status != "live" || !got.Anonymous() || got.Author == last || got.Text == "" {
					t.Fatal("missing public text or distinct alias")
				}
				last = got.Author
			}
		})
	}
}

func TestRestoreCommentPolicy(t *testing.T) {
	for _, extended := range []bool{false, true} {
		s := testStore(t)
		// SCAN is deliberately forbidden on the production app connection.
		if _, err := s.do("SCAN", 0); err != nil && strings.Contains(err.Error(), "NOPERM") {
			t.Skip("offline restore only")
		}
		now := time.Now().Unix()
		policyThread(t, s, now-commentDeleteWindow-480)
		// The snapshot has the opposite choice from the final request.
		marker := s.extendedID("writer")
		var journal []string
		if extended {
			journal = append(journal, marker)
		} else {
			_, err := s.do("HSET", s.prefix+"u:writer", "comment_choice_v1", "extend")
			must(t, err)
		}
		journal = append(journal, s.retiredID("writer"), s.detachedID(4, now-commentDeleteWindow-120))
		for range 2 {
			must(t, s.replayRetirements(strings.NewReader(s.sign("retirement-site", "", "")+"\n"+strings.Join(journal, "\n")+"\n")))
		}
		for _, id := range []int64{2, 3, 4} {
			it, err := s.get(id, "")
			must(t, err)
			if it.Anonymous() != (id != 2 || extended) || id == 2 && !extended && it.Status != "deleted" {
				t.Fatalf("incorrect replay: %d", id)
			}
		}
	}
}

func TestRestoreDeletedCommentBeforeClosure(t *testing.T) {
	live, snapshot := testStore(t), testStore(t)
	if _, err := snapshot.do("SCAN", 0); err != nil && strings.Contains(err.Error(), "NOPERM") {
		t.Skip("offline restore only")
	}
	snapshot.secret = live.secret
	now := time.Now().Unix()
	for _, s := range []*store{live, snapshot} {
		policyThread(t, s, now-480)
	}
	q := authorRequest(t, live, "writer", now)
	must(t, q.post("/delete", url.Values{"id": {"3"}, "confirm": {"yes"}, "version": {"0"}}))
	must(t, q.post("/account/comments", url.Values{"accept": {"v2"}}))
	user, err := live.lookup("writer")
	must(t, err)
	must(t, live.retireAccount(user, now, ""))
	ids, err := redis.Strings(live.do("ZRANGE", live.prefix+"retired", 0, -1))
	must(t, err)
	if len(ids) != 3 {
		t.Fatalf("missing journal entries: %d", len(ids))
	}
	journal := live.sign("retirement-site", "", "") + "\n" + strings.Join(ids, "\n") + "\n"
	must(t, snapshot.replayRetirements(strings.NewReader(journal)))
	earlier, err := snapshot.get(2, "")
	must(t, err)
	if !earlier.Anonymous() || earlier.Text != "Earlier" {
		t.Fatal("lost opt-in on restore")
	}
	deleted, err := snapshot.get(3, "")
	must(t, err)
	if deleted.Status != "deleted" {
		t.Fatal("restored a deleted comment")
	}
	checkBodyGone(t, snapshot, deleted)
	child, err := snapshot.get(4, "")
	must(t, err)
	if child.Text != "Surviving child" || child.Parent != 3 {
		t.Fatal("lost child of a deleted comment")
	}
}

func TestCommentPolicyRoutes(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	start := now - commentDeleteWindow - 480
	key := policyThread(t, s, start)
	q := authorRequest(t, s, "writer", now)
	must(t, q.login("writer", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	page := func(path string) string { return getPage(t, q.app, path, 200, session).Body.String() }
	sid, err := s.session(session.Value)
	must(t, err)
	post := func(path string, f url.Values, status int) string {
		t.Helper()
		w := httptest.NewRecorder()
		if !f.Has("csrf") {
			f.Set("csrf", sid.csrf)
		}
		r := httptest.NewRequest("POST", q.origin+path, strings.NewReader(f.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", q.origin)
		r.AddCookie(session)
		q.app.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("POST %s got %d, want %d", path, w.Code, status)
		}
		return w.Header().Get("Location")
	}
	const thread = "/item/1/policy_test"
	for _, path := range []string{"/", "/account", thread, "/submit", "/miniere"} {
		body := page(path)
		if strings.Count(body, "Accept and continue") != 1 || strings.Contains(body, "Use previous rules") || !strings.Contains(body, "including those you’ve already posted") {
			t.Fatalf("missing single acceptance on %s", path)
		}
	}
	for _, path := range []string{"/privacy", "/account/delete", "/activity", "/delete?id=2", "/anonymize?id=3"} {
		if strings.Contains(page(path), "Accept and continue") {
			t.Fatalf("blocked %s", path)
		}
	}
	post("/account/links", url.Values{"headline": {"external"}, "tab": {"new"}}, 403)
	post("/account/comments", url.Values{"choice": {"keep"}, "previous": {""}}, 400)
	post("/account/comments", url.Values{"accept": {"v2"}, "csrf": {"bad"}}, 403)
	post("/account/comments", url.Values{"accept": {"v2", "v2"}}, 400)
	confirm := q.issue("delete-account", q.deletionOwner(), now)
	for _, prior := range []string{"keep", "extend", "new"} {
		_, err = s.do("HSET", s.prefix+"u:writer", "comment_choice_v1", prior)
		must(t, err)
		if !strings.Contains(page("/"), "Accept and continue") {
			t.Fatalf("old value %q bypassed acceptance", prior)
		}
	}
	next := thread + "?order=new"
	if got := post("/account/comments", url.Values{"accept": {"v2"}, "next": {next}}, 303); got != next {
		t.Fatalf("lost original destination: %s", got)
	}
	q.User, err = s.lookup("writer")
	must(t, err)
	refused(t, q.deleteAccount(url.Values{"decision": {"delete"}, "key": {key}, "confirmation": {confirm}}))
	body := page(thread)
	if strings.Contains(page("/"), "Accept and continue") || strings.Contains(page("/account"), "Use previous rules") ||
		strings.Contains(body, "/delete?id=2") || !strings.Contains(body, "/anonymize?id=2") || !strings.Contains(body, "/anonymize?id=3") {
		t.Fatal("acceptance did not cover all comments")
	}
	post("/account/comments", url.Values{"choice": {"keep"}, "previous": {"accepted-v2"}}, 400)
	if got := post("/account/comments", url.Values{"accept": {"v2"}, "next": {"//example.org"}}, 303); got != "/" {
		t.Fatal("unsafe return address")
	}
	refused(t, q.post("/delete", url.Values{"id": {"2"}, "version": {"0"}, "confirm": {"yes"}}))
	_, err = s.run(moderate, "delete", now, "writer", 2, "", 0)
	refused(t, err)
}

func TestCommentPolicyEditedAccountClosure(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	policyThread(t, s, now-480)
	_, err := s.run(moderate, "edit", now, "writer", 3, "", 0, "Public revision")
	must(t, err)
	u, err := s.lookup("writer")
	must(t, err)
	must(t, s.retireAccount(u, now, ""))
	drainDeletion(t, s, now)
	for range 2 {
		it, err := s.get(3, "")
		must(t, err)
		if it.Text != "Public revision" || !it.Anonymous() || len(it.Author) != len("ghost-")+16 {
			t.Fatal("lost revision or wrong alias")
		}
		d, key, slot := s.location(it)
		c := d.pool.Get()
		_, err = redis.Bytes(c.Do(d.get, key, slot))
		c.Close()
		if err != redis.ErrNil {
			t.Fatalf("unredacted body survived: %v", err)
		}
		must(t, s.finishModeration())
	}
}
