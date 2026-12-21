package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"
)

// Exercise the browser implementation against Go rather than testing two
// copies of a Go solver. Only the worker tests require Node.
func solveInWorker(t *testing.T, ch challenge) string {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("no JavaScript runtime")
	}
	js := fmt.Sprintf(`
            globalThis.crypto = require("node:crypto").webcrypto;
            globalThis.postMessage = ({proof}) => { if (proof) process.stdout.write(proof); };
            require("./web/proof.js");
            onmessage({data:{bits:%d,rounds:%d,seed:%q}});
        `, ch.Bits, ch.Rounds, ch.Seed)
	out, err := exec.Command("node", "-e", js).CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	return string(out)
}

func TestWorkerProof(t *testing.T) {
	s := store{secret: []byte(token())}
	const now = 1730000000
	for _, kind := range []string{"join", "visit"} {
		ch := s.challenge(kind, "client", now)
		proof := solveInWorker(t, ch)
		_, err := s.verify(ch.Ticket, proof, kind, "client", now+1)
		must(t, err)
		_, err = s.verify(ch.Ticket, proof, kind, "another", now+1)
		refused(t, err)
		_, err = s.verify(ch.Ticket, proof, kind, "client", now+901)
		refused(t, err)
		data, err := hex.DecodeString(proof)
		must(t, err)
		copy(data[4:8], data[8:12])
		_, err = s.verify(ch.Ticket, hex.EncodeToString(data), kind, "client", now+1)
		refused(t, err)
	}
}

func TestFirstMinedCredit(t *testing.T) {
	s := testStore(t)
	endWelcomeGifts(t, s)
	a, err := newApp(s, "https://example.test")
	must(t, err)
	now := time.Now().Unix()
	w := httptest.NewRecorder()
	q := &request{app: a, Now: now, CSRF: token(), ip: net.ParseIP("192.0.2.1"),
		r: httptest.NewRequest("POST", "/join", nil), w: w}
	signup := s.challenge("join", q.CSRF, now)
	form := url.Values{"name": {"3rookie"}, "ticket": {signup.Ticket}, "proof": {solveInWorker(t, signup)}}
	must(t, q.post("/join", form))
	body := w.Body.String()
	if q.User != nil || len(w.Result().Cookies()) != 0 || strings.Contains(body, "<nav") || strings.Contains(body, "<a ") {
		t.Fatal("signup continued before the key was saved")
	}
	key := regexp.MustCompile(`>(mz_[a-zA-Z0-9_-]{43})</textarea>`).FindStringSubmatch(body)
	confirm := regexp.MustCompile(`name="confirmation" value="([^"]+)"`).FindStringSubmatch(body)
	if len(key) != 2 || len(confirm) != 2 || strings.Count(body, key[1]) != 1 {
		t.Fatal("expected a single displayed key and a separate confirmation")
	}
	reload := httptest.NewRecorder()
	q.w = reload
	must(t, q.post("/join", form))
	if !strings.Contains(reload.Body.String(), key[1]) {
		t.Fatal("resubmitting the same puzzle changed the displayed key")
	}
	f := url.Values{"confirmation": {confirm[1]}}
	refused(t, q.post("/join/confirm", f))
	f.Set("saved", "yes")
	refused(t, q.post("/join/confirm", f))
	f.Set("accept", "v2")
	guest := q.CSRF
	q.CSRF = token()
	refused(t, q.post("/join/confirm", f))
	q.CSRF, q.Now = guest, now+901
	refused(t, q.post("/join/confirm", f))
	q.Now = now
	f.Set("confirmation", strings.Replace(confirm[1], "3rookie.", "hijack.", 1))
	refused(t, q.post("/join/confirm", f))
	_, err = s.lookup("3rookie")
	refused(t, err)
	f.Set("confirmation", confirm[1])
	q.w = httptest.NewRecorder()
	must(t, q.post("/join/confirm", f))
	if q.User == nil || !q.User.accepts(key[1]) || q.w.(*httptest.ResponseRecorder).Code != http.StatusSeeOther {
		t.Fatal("confirmed signup did not activate the displayed key")
	}
	replay := &request{app: a, Now: now, CSRF: guest, ip: q.ip}
	refused(t, replay.post("/join/confirm", f))
	balance(t, s, "3rookie", 0)
	refused(t, q.post("/visit", form))

	var mining challenge
	for elapsed := int64(0); elapsed <= 600; elapsed += 30 {
		w := httptest.NewRecorder()
		q.Now, q.w = now+elapsed, w
		must(t, q.post("/reading", nil))
		if got := w.Header().Get("X-Streetcred"); got != "0:0:0" {
			t.Fatalf("reading check balance = %q", got)
		}
		if elapsed == 600 {
			must(t, json.Unmarshal(w.Body.Bytes(), &mining))
		} else if w.Code != http.StatusNoContent {
			t.Fatal("reading challenge issued early")
		}
	}
	balance(t, s, "3rookie", 0)
	// Navigate away before the worker finishes. The next page must be
	// able to start again without another ten minutes of reading.
	q.Now++
	w = httptest.NewRecorder()
	q.w = w
	must(t, q.post("/reading", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("interrupted mining did not restart: HTTP %d", w.Code)
	}
	must(t, json.Unmarshal(w.Body.Bytes(), &mining))
	form = url.Values{"ticket": {mining.Ticket}, "proof": {"invalid"}}
	q.w = httptest.NewRecorder()
	refused(t, q.post("/visit", form))
	if q.w.Header().Get("X-Streetcred-Earned") != "" {
		t.Fatal("announced a reward for an invalid proof")
	}
	balance(t, s, "3rookie", 0)
	form.Set("proof", solveInWorker(t, mining))
	w = httptest.NewRecorder()
	q.w = w
	must(t, q.post("/visit", form))
	if w.Body.String() != "5" || w.Header().Get("X-Streetcred-Earned") != "5" || w.Header().Get("X-Streetcred") != "5:1:0" {
		t.Fatal("expected a balance of 5 and a confirmed award of 5")
	}
	refused(t, q.post("/visit", form))
	balance(t, s, "3rookie", 5)
}

func TestLinkSafety(t *testing.T) {
	for _, raw := range []string{"//host", "javascript:alert(1)", "https://user@example.com", "https://example.com\\evil", "https://example.com/\u202ego"} {
		if _, err := linkKey(raw); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
	a, err := linkKey("https://Example.org/?a=1&utm_source=test#frag")
	must(t, err)
	b, err := linkKey("https://example.org?a=1")
	must(t, err)
	if a != b {
		t.Fatal("tracking bypassed duplicate check")
	}
	for _, raw := range []string{"//evil", "/\\evil", "/%5cevil", "https://evil", "/%2fevil", "/%0dX-Evil:1"} {
		if localPath(raw) != "/" {
			t.Errorf("unsafe redirect %q", raw)
		}
	}
	if localPath("/item/1#c12") != "/item/1#c12" || localPath("/item/1#c12/other") != "/item/1" ||
		localPath("//evil#c12") != "/" {
		t.Fatal("only local comment fragments should survive login")
	}
	input := "> <script>alert('hi')</script>\n    <img src=x onerror=alert(1)>\nhttps://example.com/?q=1&b=2"
	html := string(body(input))
	if strings.Contains(html, "<script") || strings.Contains(html, "<img") || !strings.Contains(html, `rel="ugc nofollow noreferrer"`) {
		t.Fatal(html)
	}
}

func TestProxyAddress(t *testing.T) {
	a, err := newApp(&store{secret: []byte(token())}, "https://example.test")
	must(t, err)
	a.proxy = true
	for _, tc := range []struct {
		network, remote, header string
		want                    int
	}{
		{"unix", "@", "192.0.2.1", 200},
		{"unix", "@", "", 429},
		{"tcp", "127.0.0.1:8080", "bogus", 429},
		{"tcp", "192.0.2.1:8080", "bogus", 200},
	} {
		r := httptest.NewRequest("GET", a.origin+"/static/site.css", nil)
		if tc.network == "unix" {
			r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.UnixAddr{Net: "unix"}))
		}
		r.RemoteAddr = tc.remote
		r.Header.Set("X-Real-IP", tc.header)
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("%+v: got %d", tc, w.Code)
		}
	}
}

func TestBrowserBoundary(t *testing.T) {
	s := testStore(t)
	key := founder(t, s, "editor")
	origin := "https://example.test"
	a, err := newApp(s, origin)
	must(t, err)
	send := func(method, path, from string, cookie *http.Cookie, form url.Values, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, origin+path, strings.NewReader(form.Encode()))
		if cookie != nil {
			r.AddCookie(cookie)
		}
		if method == "POST" {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set("Origin", from)
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: got %d, want %d", method, path, w.Code, want)
		}
		return w
	}
	login := send("GET", "/login", "", nil, nil, 200)
	guest := login.Result().Cookies()[0]
	csrf := regexp.MustCompile(`name="csrf" value="([^"]+)"`).FindStringSubmatch(login.Body.String())[1]
	form := url.Values{"name": {"editor"}, "key": {key}, "csrf": {csrf}, "next": {"//evil.test"}}
	send("POST", "/login", "https://evil.test", guest, form, 403)
	send("POST", "/login", origin, nil, form, 403)
	good := send("POST", "/login", origin, guest, form, 303)
	if good.Header().Get("Location") != "/" {
		t.Fatal("unsafe login redirect")
	}
	session := good.Result().Cookies()[0]
	send("POST", "/edit/preview", origin, guest, form, 401)
	send("POST", "/edit/preview", origin, session, form, 403)
	send("POST", "/replies/read", origin, session, form, 403)
	if session.Domain != "" || !session.Secure || !session.HttpOnly || !strings.HasPrefix(session.Name, "__Host-") || session.SameSite != http.SameSiteLaxMode {
		t.Fatal("weak session cookie")
	}
	send("POST", "/logout", origin, session, form, 403)
	form.Set("csrf", a.sign("form", session.Value, ""))
	form.Set("title", "<img src=x onerror=alert(1)>")
	form.Set("text", "<script>alert(1)</script>")
	form.Set("byline", "named")
	posted := send("POST", "/submit", origin, session, form, 303)
	for _, path := range []string{"/", posted.Header().Get("Location"), "/new", "/submit", "/account", "/review", "/replies", "/saved", "/activity", "/u/editor", "/about", "/communities", "/comments", "/search?q=img"} {
		page := send("GET", path, "", session, nil, 200)
		if page.Header().Get("Content-Security-Policy") == "" || strings.Contains(page.Body.String(), "<script>alert") || strings.Contains(page.Body.String(), "<img src=x") {
			t.Fatal("unsafe page", path)
		}
	}
	guestPage := send("GET", "/", "", nil, nil, 200)
	if bytes.Contains(guestPage.Body.Bytes(), []byte(form.Get("csrf"))) || len(guestPage.Result().Cookies()) > 0 {
		t.Fatal("cache contains personal data")
	}
	// Only the story endpoints get a larger form budget. Supplementary
	// characters each take twelve bytes on the URL-encoded wire.
	form.Set("text", strings.Repeat("x", 33<<10))
	send("POST", "/comment", origin, session, form, 400)
	send("POST", "/edit/preview", origin, session, form, 400)
	quote := send("POST", "/submit", origin, session, form, 200)
	if !strings.Contains(quote.Body.String(), `name="price" value="8"`) || !strings.Contains(quote.Body.String(), form.Get("text")) {
		t.Fatal("old form should show the price and keep the draft")
	}
	form.Set("text", strings.Repeat("🙂", storyTextLimit+1))
	send("POST", "/submit", origin, session, form, 400)
	form.Set("text", strings.Repeat("🙂", storyTextLimit))
	form.Set("price", "10")
	send("POST", "/submit", origin, session, form, 303)
	balance(t, s, "editor", 4096-4-10)
	form.Set("padding", strings.Repeat("x", 33<<10))
	send("POST", "/submit", origin, session, form, 400)
	send("POST", "/logout", origin, session, url.Values{"csrf": form["csrf"]}, 303)
	send("GET", "/account", "", session, nil, 303)
	for _, path := range []string{"/", "/new?page=2", "/search?q=a%20b&view=new"} {
		r := httptest.NewRequest("GET", "https://www.example.test"+path, nil)
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != 308 || w.Header().Get("Location") != origin+path || w.Header().Get("Set-Cookie") != "" {
			t.Errorf("www failed to route %s to the main site", path)
		}
	}
	// Even a non-path request target must stay on the canonical origin.
	opaque := httptest.NewRequest("GET", "https://www.example.test/", nil)
	opaque.URL = &url.URL{Scheme: "x", Opaque: ".invalid"}
	redirect := httptest.NewRecorder()
	a.ServeHTTP(redirect, opaque)
	if redirect.Code != 308 || redirect.Header().Get("Location") != origin+"/" {
		t.Error("non-path www redirect escaped the main site")
	}
	for host, want := range map[string]int{"apple.example.test": 302, "attacker.test": 421, "admin.example.test": 421} {
		r := httptest.NewRequest("GET", "https://"+host+"/", nil)
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != want || (want == 302 && w.Header().Get("Location") != origin+"/s/apple") {
			t.Fatal(host, w.Code)
		}
	}
}

func TestUnreadCommentReplies(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	for _, name := range []string{"alice", "bob", "carol"} {
		founder(t, s, name)
	}
	a, err := newApp(s, "https://example.test")
	must(t, err)
	alice, err := s.lookup("alice")
	must(t, err)
	q := &request{app: a, Now: now, User: alice}
	view := func(path string) string {
		t.Helper()
		w := httptest.NewRecorder()
		q.w, q.r = w, httptest.NewRequest("GET", path, nil)
		must(t, q.read(path))
		return w.Body.String()
	}
	post := func(name string, root, parent int64) *item {
		t.Helper()
		it := &item{Root: root, Parent: parent, content: content{Text: "Hello"}}
		_, err := s.insert(it, name, "", "", now)
		must(t, err)
		return it
	}
	story := post("alice", 0, 0)
	post("bob", story.ID, story.ID)
	parent := post("alice", story.ID, story.ID)
	post("alice", story.ID, parent.ID)
	if strings.Contains(view("/"), `class="unread"`) {
		t.Fatal("a story response or self-reply triggered the envelope")
	}
	first := post("bob", story.ID, parent.ID)
	if !strings.Contains(view("/"), `aria-label="1 unread reply"`) {
		t.Fatal("missing unread indicator")
	}
	page := view("/replies")
	if !strings.Contains(page, `data-unread="`+num(first.ID)+`"`) || strings.Count(page, `class="unread-label"`) != 1 ||
		!strings.Contains(page, `class="down-arrow" value="down" data-cost="2"`) {
		t.Fatal("wrong inbox markers or comment arrows")
	}

	// A GET is not a read receipt. Another reply may arrive before the
	// browser acknowledges the visible comment. Duplicate receipts are safe.
	second := post("carol", story.ID, parent.ID)
	other := post("carol", story.ID, first.ID)
	if !strings.Contains(view("/account"), `aria-label="2 unread replies"`) {
		t.Fatal("wrong unread count")
	}
	for i := 0; i < 2; i++ {
		w := httptest.NewRecorder()
		q.w = w
		must(t, q.post("/replies/read", url.Values{"id": {num(first.ID), num(other.ID)}}))
		if w.Body.String() != "1" {
			t.Fatal("receipt cleared a newer reply")
		}
	}
	bobReply, err := s.get(other.ID, "bob")
	must(t, err)
	if !bobReply.Unread {
		t.Fatal("one account changed another account's unread state")
	}
	_, err = s.run(moderate, "remove", now, "alice", second.ID, "")
	must(t, err)
	if strings.Contains(view("/"), `class="unread"`) {
		t.Fatal("removed reply still triggers the indicator")
	}
}

func TestOwnVoteArrows(t *testing.T) {
	a, err := newApp(nil, "https://example.test")
	must(t, err)
	p := &page{request: &request{app: a, User: &account{Name: "writer"}}}
	for _, id := range []int64{1, 2} {
		it := &item{ID: id, Root: 1, Status: "live", Author: "writer"}
		var out strings.Builder
		must(t, a.resources(english).pages.ExecuteTemplate(&out, "score", row{p, it}))
		html := out.String()
		if strings.Count(html, "disabled") != 2 || strings.Contains(html, "<form") ||
			!strings.Contains(html, `aria-label="Upvote"`) || !strings.Contains(html, `aria-label="Downvote"`) {
			t.Errorf("expected both arrows disabled on own item %d: %s", id, html)
		}
	}
}

func TestVotedArrows(t *testing.T) {
	a, err := newApp(nil, "https://example.test")
	must(t, err)
	p := &page{request: &request{app: a, User: &account{Name: "reader"}}}
	for _, tc := range []struct{ vote, disabled string }{
		{"up", "Downvote"}, {"down", "Upvote"},
	} {
		for _, undo := range []bool{true, false} {
			it := &item{Status: "live", Author: "writer", Vote: tc.vote, Undo: undo, VoteCost: 2}
			var out strings.Builder
			must(t, a.resources(english).pages.ExecuteTemplate(&out, "score", row{p, it}))
			html := out.String()
			if strings.Count(html, `<svg`) != 2 || strings.Count(html, "disabled") != 1 ||
				!strings.Contains(html, `aria-label="`+tc.disabled+`"`) ||
				strings.Contains(html, `value="undo"`) != undo {
				t.Errorf("unexpected arrows for %s vote (undo %t): %s", tc.vote, undo, html)
			}
		}
	}
}

func TestVoteWithoutCredit(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	founder(t, s, "reader")
	story := &item{content: content{Title: "Test story"}}
	_, err := s.insert(story, "writer", "", "", now)
	must(t, err)
	q := authorRequest(t, s, "reader", now)
	q.r = httptest.NewRequest("POST", "/vote", nil)
	for _, tc := range []struct {
		action, price string
		balance, used int
	}{
		{"up", "2", 0, 0},
		{"down", "3", 2, dailyEarningLimit},
	} {
		_, err := s.do("HSET", s.prefix+"u:reader", "balance", tc.balance, "earned_day", now/86400, "earned", tc.used)
		must(t, err)
		q.User, err = s.lookup("reader")
		must(t, err)
		form := url.Values{"id": {num(story.ID)}, "action": {tc.action}, "cost": {tc.price}, "next": {story.Link()}}
		w := httptest.NewRecorder()
		q.w = w
		must(t, q.vote(form))
		doc := w.Body.String()
		if w.Code != 400 || !strings.Contains(doc, "Not enough streetcred.") ||
			!strings.Contains(doc, "This vote costs "+tc.price+".") || !strings.Contains(doc, `href="/about#mining"`) ||
			!strings.Contains(doc, `href="`+story.Link()+`" data-back`) {
			t.Fatal("missing vote price, mining guide or return link")
		}
		if strings.Contains(doc, "Keep reading") != (tc.used == 0) || strings.Contains(doc, "after midnight UTC") != (tc.used == dailyEarningLimit) {
			t.Fatal("incorrect advice for the daily allowance")
		}
		balance(t, s, "reader", int64(tc.balance))
		it, err := s.get(story.ID, "reader")
		must(t, err)
		if it.Vote != "" {
			t.Fatal("recorded an unaffordable vote")
		}
	}
}

func TestDownvoteConfirmation(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "writer")
	founder(t, s, "voter")
	story := &item{content: content{Title: "Test story"}}
	_, err := s.insert(story, "writer", "", "", now)
	must(t, err)
	comment := &item{Root: story.ID, Parent: story.ID, content: content{Text: "Test comment"}}
	_, err = s.insert(comment, "writer", "", "", now)
	must(t, err)
	a, err := newApp(s, "https://example.test")
	must(t, err)
	voter, err := s.lookup("voter")
	must(t, err)
	for _, tc := range []struct {
		id, price int64
	}{{story.ID, 3}, {comment.ID, 2}} {
		w := httptest.NewRecorder()
		q := &request{app: a, User: voter, Now: now, w: w, r: httptest.NewRequest("POST", "/vote", nil)}
		form := url.Values{"id": {num(tc.id)}, "action": {"down"}, "next": {story.Link()}}
		must(t, q.vote(form))
		if !strings.Contains(w.Body.String(), "Are you sure?") ||
			!strings.Contains(w.Body.String(), `name="cost" value="`+num(tc.price)+`"`) {
			t.Fatal("confirmation missing or wrong price")
		}
		form.Set("cost", "1")
		refused(t, q.vote(form))
		balance(t, s, voter.Name, 4096)
		form.Set("cost", num(tc.price))
		q.w = httptest.NewRecorder()
		must(t, q.vote(form))
		refused(t, q.vote(form))
		got, err := s.get(tc.id, voter.Name)
		must(t, err)
		if got.Vote != "down" || got.Score != -1 || !got.Undo || got.VoteCost != tc.price {
			t.Fatalf("wrong downvote state for item %d", tc.id)
		}
		balance(t, s, voter.Name, 4096-tc.price)
		balance(t, s, "writer", 4091)
		_, err = s.run(votes, "undo", now+59, voter.Name, tc.id)
		must(t, err)
		balance(t, s, voter.Name, 4096)
	}

	// A tab opened before deployment must get the original two-credit refund.
	founder(t, s, "legacy")
	_, err = s.do("HSET", s.prefix+"u:legacy", "balance", 100)
	must(t, err)
	_, err = s.do("HSET", s.prefix+"i:"+num(story.ID)+":votes", "legacy", "down:"+num(now))
	must(t, err)
	old, err := s.get(story.ID, "legacy")
	must(t, err)
	if !old.Undo || old.VoteCost != 2 {
		t.Fatal("legacy vote displays the wrong refund")
	}
	_, err = s.run(votes, "undo", now+1, "legacy", story.ID)
	must(t, err)
	balance(t, s, "legacy", 102)
}

func TestLongThreadNewest(t *testing.T) {
	s := testStore(t)
	a, err := newApp(s, "https://example.test")
	must(t, err)
	founder(t, s, "author")
	now := time.Now().Unix()
	story := &item{content: content{Title: "Long thread"}}
	_, err = s.insert(story, "author", "", "", now)
	must(t, err)
	parent := story.ID
	for i := 1; i <= 110; i++ {
		it := &item{Root: story.ID, Parent: parent, content: content{Text: fmt.Sprintf("Reply number %03d", i)}}
		_, err = s.insert(it, "author", "", "", now)
		must(t, err)
		parent = it.ID
	}
	for path, count := range map[string]int{
		"/item/1/long_thread": 110, "/item/1/long_thread?focus=111": 110, "/item/1/long_thread?page=2": 110,
		"/item/1/long_thread?show=new": 110, "/item/1/long_thread?show=new&since=5": 106,
		"/item/1/long_thread?show=new&since=108": 3, "/item/1/long_thread?show=new&since=111": 0,
	} {
		r := httptest.NewRequest("GET", "https://example.test"+path, nil)
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		html := w.Body.String()
		if w.Code != 200 || strings.Count(html, `class="comment"`) != count || strings.Contains(html, `class="pager"`) {
			t.Fatal(path, w.Code, "unexpected comment count")
		}
		if strings.Count(html, `data-open-all hidden>Open all threads</button>`) != 1 {
			t.Fatal(path, "expected one initially hidden control for reopening threads")
		}
		// Switching sort order must land on the tabs, even without JavaScript.
		since := r.URL.Query().Get("since")
		if since == "" {
			since = "0"
		}
		if !strings.Contains(html, `id="comments" class="bar thread-tabs"`) ||
			!strings.Contains(html, `href="/item/1/long_thread#comments"`) ||
			!strings.Contains(html, `href="/item/1/long_thread?show=new#comments"`) ||
			!strings.Contains(html, `href="/item/1/long_thread?show=new&amp;since=`+since+`#comments"`) {
			t.Fatal(path, "missing comments anchor or view link")
		}
		if count == 0 {
			if !strings.Contains(html, `href="/item/1/long_thread?show=new#comments">See the latest</a>`) {
				t.Fatal(path, "empty view links back to the top of the story")
			}
			continue
		}
		// Only the full thread can handle a timestamp in place. All views
		// must still provide a complete link for opening in another tab.
		fullThread := !strings.Contains(path, "show=new")
		if strings.Contains(html, `class="fold link" data-count="110"`) != fullThread {
			t.Fatal(path, "fold count must include only the displayed branch")
		}
		link := "#c111"
		if !fullThread {
			link = "/item/1/long_thread" + link
		}
		if strings.Contains(html, "data-discussion") != fullThread ||
			!strings.Contains(html, `class="comment-time" href="`+link+`"`) {
			t.Fatal(path, "wrong timestamp navigation")
		}
		if count == 3 && (strings.Index(html, `id="c111"`) > strings.Index(html, `id="c110"`) || strings.Contains(html, `id="c108"`)) {
			t.Fatal("newest filter incorrect")
		}
	}

	getPage(t, a, "/item/1/long_thread?focus=999", 404, nil)
	// Replying to an early parent lands on the new comment. Only other
	// readers' replies enter "Next new".
	founder(t, s, "reader")
	reader, err := s.lookup("reader")
	must(t, err)
	w := httptest.NewRecorder()
	q := &request{app: a, Now: now, User: reader, w: w, r: httptest.NewRequest("POST", "/comment", nil)}
	must(t, q.post("/comment", url.Values{"byline": {"named"}, "comment_policy": {"1"}, "root": {"1"}, "parent": {"2"}, "text": {"My reply"}}))
	location := w.Header().Get("Location")
	if w.Code != http.StatusSeeOther || location != "/item/1#c112" {
		t.Fatal("wrong comment redirect", w.Code, location)
	}
	short, _, _ := strings.Cut(location, "#")
	path := getPage(t, a, short, 302, nil).Header().Get("Location")
	w = httptest.NewRecorder()
	q.w, q.r = w, httptest.NewRequest("GET", path, nil)
	must(t, q.read(q.r.URL.Path))
	html := w.Body.String()
	if !strings.Contains(html, `id="c112" data-own`) || strings.Count(html, "data-own") != 1 ||
		strings.Count(html, "data-seq=") != 110 || !strings.Contains(html, "My reply") {
		t.Fatal("expected one personal comment and 110 other replies on the destination page")
	}
}

func TestMasthead(t *testing.T) {
	a, err := newApp(testStore(t), "https://example.test")
	must(t, err)
	page := getPage(t, a, "/", 200, nil).Body.String()
	// Both scripts must run before the browser reaches the masthead.
	// A module or a deferred script lets the fallback sunset paint first.
	head, body, found := strings.Cut(page, "</head>")
	scripts := regexp.MustCompile(`<script src="/static/landscape\.js\?v=\d+"></script>\s*<script src="/static/sky\.js\?v=\d+"></script>`)
	if !found || !scripts.MatchString(head) {
		t.Fatal("expected synchronous artwork and renderer scripts in the head")
	}
	for _, file := range []string{"landscape.js", "sky.js"} {
		w := getPage(t, a, "/static/"+file, 200, nil)
		if !strings.Contains(w.Header().Get("Content-Type"), "javascript") || w.Body.Len() == 0 {
			t.Errorf("unusable sky script %s", file)
		}
	}
	_, after, found := strings.Cut(body, `class="brand"`)
	if !found || !strings.Contains(after, `<canvas aria-hidden="true"`) {
		t.Fatal("the wordmark must be measurable before the sky is drawn")
	}
	css := getPage(t, a, "/static/site.css", 200, nil).Body.String()
	if !strings.Contains(css, "/static/sky.svg") {
		t.Fatal("missing static sky fallback")
	}
	getPage(t, a, "/static/sky.svg", 200, nil)
}

func TestEarlyTheme(t *testing.T) {
	a, err := newApp(testStore(t), "https://example.test")
	must(t, err)
	w := getPage(t, a, "/", 200, nil)
	head, _, ok := strings.Cut(w.Body.String(), "rel=\"stylesheet\"")
	meta, rest, found := strings.Cut(head, "<script>")
	script, _, closed := strings.Cut(rest, "</script>")
	if !ok || !found || !closed || script != themeInit {
		t.Fatal("saved theme must be applied before the stylesheet")
	}
	for _, tag := range []string{
		`<meta name="color-scheme" content="light dark">`,
		`<meta name="theme-color" content="#e7e6f0" media="(prefers-color-scheme: light)">`,
		`<meta name="theme-color" content="#14151d" media="(prefers-color-scheme: dark)">`,
	} {
		if !strings.Contains(meta, tag) {
			t.Errorf("missing system theme fallback %s", tag)
		}
	}
	csp := w.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, scriptHash(script)) || strings.Contains(csp, "'unsafe-inline'") {
		t.Fatal("theme script must be allowed by its exact hash")
	}
	header, footer, found := strings.Cut(w.Body.String(), "<main ")
	if !found || !strings.Contains(header, `class="theme-picker"`) || !strings.Contains(footer, `class="theme-picker"`) {
		t.Fatal("missing header or footer theme picker")
	}
}

func TestThemeFallbacks(t *testing.T) {
	a, err := newApp(testStore(t), "https://example.test")
	must(t, err)
	game := getPage(t, a, "/miniere", 200, nil).Body.String()
	if !strings.Contains(game, `<meta name="color-scheme" content="dark">`) ||
		!strings.Contains(game, `<meta name="theme-color" content="#100e20">`) {
		t.Fatal("Miniere must advertise its own dark theme")
	}

	// A saved preference sets data-theme. The system fallback must use
	// the same palette and only match while that attribute is absent.
	manual := regexp.MustCompile(`:root\[data-theme=dark\]\s*\{([^}]+)\}`)
	system := regexp.MustCompile(`@media\s*\(prefers-color-scheme:\s*dark\)\s*\{\s*:root:not\(\[data-theme\]\)\s*\{([^}]+)\}`)
	for _, sheet := range []string{"site.css", "offline.css"} {
		css, err := files.ReadFile("web/" + sheet)
		must(t, err)
		m, s := manual.FindSubmatch(css), system.FindSubmatch(css)
		if m == nil || s == nil || !bytes.Equal(bytes.Join(bytes.Fields(m[1]), nil), bytes.Join(bytes.Fields(s[1]), nil)) {
			t.Errorf("%s: system and explicit dark palettes differ or are missing", sheet)
		}
	}
}

func TestThemePreference(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("no JavaScript runtime")
	}
	const test = `
const assert = require("node:assert/strict");
const source = require("node:fs").readFileSync(0,"utf8");
function page(saved, dark, {blocked, staticMedia} = {}) {
  const media = {matches:dark, addEventListener(type, fn){this[type]=fn}};
  const window = {matchMedia:()=>media, addEventListener(type,fn){this[type]=fn}};
  if (staticMedia) delete media.addEventListener;
  if (dark === undefined) delete window.matchMedia;
  const root = {dataset:{}}, scheme = {content:"light dark"};
  const color = {content:"#e7e6f0", media:"(prefers-color-scheme: light)", removeAttribute(name){delete this[name]}};
  const darkColor = {content:"#14151d", remove(){this.removed=true}};
  const document = {documentElement:root, querySelector:()=>scheme, querySelectorAll:()=>[color,darkColor]};
  const localStorage = {
    getItem(){ if(blocked) throw Error(); return saved; },
    setItem(key, value){ if(blocked) throw Error(); saved=value; },
    removeItem(){ if(blocked) throw Error(); saved=null; }
  };
  const theme = require("node:vm").runInNewContext(source+"\nsiteTheme",{document,window,localStorage});
  let state;
  theme.subscribe((mode,resolved)=>{state=[mode,resolved]});
  return {
    check(mode,resolved) {
      assert.deepEqual(state,[mode,resolved]);
      assert.equal(root.dataset.theme,resolved);
      assert.equal(scheme.content,resolved);
      assert.equal(color.media,undefined);
      assert.equal(darkColor.removed,true);
      assert.equal(color.content,resolved==="dark"?"#14151d":"#e7e6f0");
    },
    system(dark){media.matches=dark;media.change()},
    choose(mode){theme.select(mode);if(!blocked)assert.equal(saved,mode==="system"?null:mode)},
    otherTab(value){saved=value;window.storage({key:value===null?null:"theme"})},
    resume(value){saved=value;window.pageshow({persisted:true})}
  };
}
page("light",true).check("light","light");
page("dark",false).check("dark","dark");
page("unknown",false).check("system","light");
const tab = page(null,true);
tab.check("system","dark");
tab.system(false); tab.check("system","light");
tab.choose("light"); tab.system(true); tab.check("light","light");
tab.choose("system"); tab.check("system","dark");
tab.otherTab("light"); tab.check("light","light");
tab.otherTab(null); tab.check("system","dark");
tab.resume("dark"); tab.system(false); tab.check("dark","dark");
const privateTab = page(null,true,{blocked:true});
privateTab.check("system","dark");
privateTab.choose("light"); privateTab.check("light","light");
page(null,true,{staticMedia:true}).check("system","dark");
const noMedia = page(null);
noMedia.check("system","light");
noMedia.choose("dark"); noMedia.check("dark","dark");
`
	cmd := exec.Command("node", "-e", test)
	cmd.Stdin = strings.NewReader(themeInit)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestEarlyActionControls(t *testing.T) {
	s := testStore(t)
	now := time.Now().Unix()
	key := founder(t, s, "reader")
	founder(t, s, "author")
	story := &item{content: content{Title: "Early controls"}}
	_, err := s.insert(story, "author", "", "", now)
	must(t, err)
	_, err = s.insert(&item{Root: story.ID, Parent: story.ID, content: content{Text: "Reply"}}, "author", "", "", now)
	must(t, err)
	q := authorRequest(t, s, "reader", now)
	must(t, q.login("reader", key))
	cookie := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	check := func(path string, dialogs ...string) {
		t.Helper()
		html := getPage(t, q.app, path, 200, cookie).Body.String()
		before, script, found := strings.Cut(html, `<script src="/static/controls.js?`)
		tag, _, _ := strings.Cut(script, ">")
		if !found || strings.Contains(tag, "defer") || strings.Contains(tag, "async") ||
			!strings.HasSuffix(strings.TrimSpace(before), `<main id="main">`) || strings.Count(html, `<script src="/static/controls.js?`) != 1 {
			t.Fatal(path, "expected controls once, after navigation and before any items")
		}
		for _, id := range dialogs {
			if !strings.Contains(before, `<dialog id="`+id+`"`) {
				t.Fatal(path, "missing early confirmation dialog", id)
			}
		}
	}
	for _, path := range []string{story.Permalink(), story.Permalink() + "?show=new", "/comments"} {
		check(path, "downvote", "report", "anonymous-post")
	}
	check("/submit", "anonymous-post")
	_, err = s.do("SADD", s.prefix+"following:reader", "music")
	must(t, err)
	check("/account")
}

func TestEarlyAnonymousConfirmation(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("no JavaScript runtime")
	}
	// With the rest of the discussion still in transit, a plain submit
	// would immediately spend 12 credits. Run just the early script.
	const test = `
const assert = require("node:assert/strict");
const clicks = [];
const dialog = {showModal(){ this.open = true; }};
const document = {
  querySelector:s=>s==="#anonymous-post" ? dialog : null,
  addEventListener(type, fn){ if (type==="click") clicks.push(fn); }
};
const submissions = [];
const form = {reportValidity:()=>true, requestSubmit:button=>submissions.push(button)};
const button = {form, value:"anonymous"};
const HTMLFormElement = {prototype:form};
require("node:vm").runInNewContext(require("node:fs").readFileSync("web/controls.js","utf8"),
  {document, HTMLFormElement});
async function click(choice) {
  let prevented = false;
  const event = {target:{closest:s=>s==="button[value=anonymous]" ? button : null},
    preventDefault(){ prevented = true; }};
  const done = Promise.all(clicks.map(fn=>fn(event)));
  assert(prevented && dialog.open);
  assert.deepEqual(submissions, []);
  dialog.open = false;
  dialog.returnValue = choice;
  dialog.onclose();
  await done;
}
(async () => {
  await click("cancel");
  await click("post");
  assert.deepEqual(submissions, [button]);
})();
`
	if out, err := exec.Command("node", "-e", test).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestIdleWebRefresh(t *testing.T) {
	p := &page{request: &request{r: httptest.NewRequest("GET", "/", nil)}, View: "feed"}
	if !p.CanReload() || !p.Refreshable() {
		t.Fatal("reading view cannot refresh")
	}
	for _, view := range []string{"submit", "edit", "account", "miniere"} {
		p.View = view
		if p.Refreshable() {
			t.Fatal("unsafe refresh", view)
		}
	}
	p.View, p.r.Method = "thread", "POST"
	if p.CanReload() || p.Refreshable() {
		t.Fatal("refresh would replay a POST")
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("no JavaScript runtime")
	}
	const test = `
const assert=require("node:assert/strict");
let modal=false, count=0, last, change, allowed=false;
const refresh={hidden:true};
const display={matches:false,addEventListener(type,fn){assert.equal(type,"change");change=fn;}};
const draft={value:"new comment",defaultValue:""};
const document={
  documentElement:{dataset:{release:"current"}},addEventListener(){},
  querySelector:s=>s==="#refresh-app" ? refresh : s.includes("dialog[open]") && modal,querySelectorAll:()=>[]
};
const ctx={document,navigator:{},confirm:()=>allowed,window:{getSelection:()=>({isCollapsed:true}),addEventListener(){},
  matchMedia(q){assert.equal(q,"(display-mode: standalone)");return display;}},
  sessionStorage:{getItem:()=>last,setItem:(key,v)=>{last=v}},
  location:{reload(){count++;}},setInterval(){}};
require("node:vm").runInNewContext(["controls","app"].map(name => require("node:fs").readFileSync("web/"+name+".js","utf8")).join("\n"),ctx);
document.querySelectorAll=()=>[draft];
function poll(release) {ctx.refreshIfChanged({ok:true,headers:{get:()=>release}});}
poll("next");
draft.value="";
modal=true;poll("next");
modal=false;poll("current");poll(null);
document.hidden=true;poll("next");
assert.equal(count,0);
document.hidden=false;poll("next");poll("next");
assert.equal(count,1);
assert.equal(refresh.hidden,true);
display.matches=true;change();
assert.equal(refresh.hidden,false);
refresh.onclick();assert.equal(count,2);
draft.value="keep this";
refresh.onclick();assert.equal(count,2);
allowed=true;refresh.onclick();assert.equal(count,3);
display.matches=false;change();assert.equal(refresh.hidden,true);
ctx.navigator.standalone=true;change();assert.equal(refresh.hidden,false);
`
	if out, err := exec.Command("node", "-e", test).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestBalanceAcrossTabs(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("no JavaScript runtime")
	}
	const test = `
const assert = require("node:assert/strict");
const source = require("node:fs").readFileSync("web/balance.js","utf8");
const channels = new Set();
let messages = 0;
class Channel {
  constructor(name){ this.name = name; channels.add(this); }
  postMessage(data) {
    messages++;
    for (const other of channels) {
      if (other !== this && other.name === this.name) other.onmessage({data});
    }
  }
  close(){ channels.delete(this); }
}
function tab(account, balance, tx, blocked=false) {
  const counter = {textContent:String(balance),dataset:{account,tx,held:0}};
  const window = {addEventListener(type, fn){this[type]=fn}};
  const track = require("node:vm").runInNewContext(source+"\ntrackBalance",
    {window, BroadcastChannel:blocked ? undefined : Channel});
  let changes = 0;
  const update = track(counter,()=>changes++);
  return {
    receive(value){update(...value.split(':').map(Number))},
    state(){return [+counter.textContent, +counter.dataset.held, changes]},
    window
  };
}
const a = tab(1,12,4), b = tab(1,12,4), other = tab(2,20,1);
messages = 0;
a.receive("10:5:0");
assert.deepEqual(b.state(),[10,0,1]);
assert.deepEqual(other.state(),[20,0,0]);
b.receive("12:4:0"); // A delayed reply cannot roll the balance back.
b.receive("10:5:0");
assert.equal(messages,1);
assert.deepEqual(a.state(),[10,0,1]);
const slow = tab(1,12,4);
assert.deepEqual(slow.state(),[10,0,1]);
b.window.pagehide();
const fresh = tab(1,2,6); // A full navigation after posting.
assert.deepEqual(a.state(),[2,0,2]);
assert.deepEqual(b.state(),[10,0,1]);
b.window.pageshow({persisted:true});
assert.deepEqual(b.state(),[2,0,2]);
fresh.receive("2:7:8");
assert.deepEqual(b.state(),[2,8,3]);
const blocked = tab(1,2,7,true);
blocked.receive("7:8:0");
assert.deepEqual(blocked.state(),[7,0,1]);
assert.deepEqual(b.state(),[2,8,3]);
`
	if out, err := exec.Command("node", "-e", test).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestNativeCommentTyping(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("no JavaScript runtime")
	}
	// The reading timer, reaction menu and draft saver should not run
	// JavaScript for each character typed anywhere in a thread.
	const test = `
const elements = {"#visit": {dataset:{limit:"100"}}, "[data-balance]": {textContent:"100",dataset:{held:"0",tx:"1",account:"1"}}};
const document = {
  currentScript: {dataset:{comments:"test"}},
  querySelector: s => elements[s] || null,
  querySelectorAll: () => [],
  addEventListener(type) {
    if (["keydown","keypress","keyup","beforeinput","input","compositionupdate"].includes(type))
      throw Error("document-wide " + type + " handler");
  }
};
require("node:vm").runInNewContext(["balance","controls","app","publish"].map(name => require("node:fs").readFileSync("web/"+name+".js", "utf8")).join("\n"),
  {document, window:document, setInterval(){}});
`
	if out, err := exec.Command("node", "-e", test).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestAutomaticCommentDraft(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("no JavaScript runtime")
	}
	const test = `
const assert = require("node:assert/strict");
const source = require("node:fs").readFileSync("web/publish.js","utf8");
const key = "mz:draft:comment:reader:1";
const draft = JSON.stringify({text:"Hi u/alice",time:Date.now()-60000});
const localStorage = {
  [key]:draft,
  getItem(k){return this[k] ?? null},
  setItem(k,v){this[k]=v},
  removeItem(k){delete this[k]}
};
function visit(value="") {
  const field = Object.assign(new EventTarget(),{value,hasAttribute:()=>false});
  const form = Object.assign(new EventTarget(),{
    elements:{text:field,parent:{value:"1"}}
  });
  const document = Object.assign(new EventTarget(),{
    currentScript:{dataset:{comments:"reader"}},
    querySelector:()=>form,
    createElement(){throw Error("Saving drafts should add no UI")}
  });
  const window = new EventTarget();
  require("node:vm").runInNewContext(source,{document,window,localStorage,Event,setTimeout,clearTimeout});
  return {field,form,leave:()=>window.dispatchEvent(new Event("pagehide"))};
}
const first = visit();
assert.equal(first.field.value,"Hi u/alice");
first.leave();
assert.equal(localStorage[key],draft); // Reading a draft doesn't extend its lifetime.
const early = visit("Already typing");
assert.equal(early.field.value,"Already typing");
early.leave();
assert.equal(JSON.parse(localStorage[key]).text,"Already typing");
const next = visit();
next.field.value="";
next.field.dispatchEvent(new Event("input"));
next.leave();
assert.equal(localStorage.getItem(key),null);
localStorage[key]=draft;
visit().form.dispatchEvent(new Event("published"));
assert.equal(localStorage.getItem(key),null);
// The second tab saves before the first tab's debounce timer fires.
// Publishing the first comment may only clear a draft it actually used.
localStorage[key]=draft;
const one=visit(), two=visit();
function type(tab,text) {
  tab.field.value=text;
  tab.field.dispatchEvent(new Event("input"));
}
type(one,"Publish me");
type(two,"Keep me");
two.leave();
assert.equal(JSON.parse(localStorage[key]).text,"Keep me");
one.leave();
assert.equal(one.field.value,"Publish me");
one.form.dispatchEvent(new Event("published"));
assert.equal(visit().field.value,"Keep me");
`
	if out, err := exec.Command("node", "-e", test).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestInboxReplyHighlight(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("no JavaScript runtime")
	}
	// The tab last saw this thread at 1. Another tab has read through
	// sequence 80, then we post from Replies without opening the thread.
	const test = `
const assert = require("node:assert/strict");
const vm = require("node:vm");
const [controls, app] = ["controls","app"].map(name => require("node:fs").readFileSync("web/"+name+".js", "utf8"));
function visit(search, hash='', boundary=80) {
  const highlights = [];
  const writes = [];
  const link = new URL("https://example.test/item/33?show=new&since=0#comments");
  link.hidden = true;
  const elements = {
    "[data-thread]": {dataset:{thread:"33", latest:"83", since:"0", newLabel:"NUOVO"}, querySelector:s=>elements[s]},
    "[data-open-all]": {},
    "[data-since-link]": link,
    "[data-jump]": {}
  };
  const comments = ["75", "82"].map(seq => ({
    dataset:{seq},
    querySelector(selector) {
      assert.equal(selector, ".comment-heading");
      return {dataset:{set newLabel(value) {
        assert.equal(value, "NUOVO");
        highlights.push(seq);
      }}};
    }
  }));
  const context = vm.createContext({
    URLSearchParams, location:{pathname:"/item/33", search, hash},
    sessionStorage:{getItem:()=>"1", setItem:(key,value)=>writes.push([key,value])},
    localStorage:{getItem:()=>'{"33":80}', setItem:(key,value)=>writes.push([key,value])},
    document:{
      documentElement:{classList:{add(){}}},
      querySelector:s=>elements[s] || null,
      addEventListener(){}
    }
  });
  vm.runInContext(controls, context);
  context.initThread(elements["[data-thread]"]);
  assert.equal(link.hidden, false);
  if (!search && !hash) assert.equal(link.search, "?show=new&since=80");
  assert.deepEqual(writes, []);
  // Only after parsing the comments can we identify a reader's own post.
  context.document.querySelectorAll = s=>s===".comment[data-seq]" ? comments : [];
  context.document.getElementById = id=>id==="c83" ? {hasAttribute:k=>k==="data-own"} : null;
  vm.runInContext(app, context);
  assert.deepEqual(writes, [["visit-33",boundary], ["threads",'{"33":83}']]);
  assert.equal(link.href, "https://example.test/item/33?show=new&since="+boundary+"#comments");
  return highlights;
}
assert.deepEqual(visit("?focus=83"), []);
assert.deepEqual(visit("", "#c83"), []);
assert.deepEqual(visit("?focus=75", "#c83"), []);
assert.deepEqual(visit(""), ["82"]);
assert.deepEqual(visit("?show=new", "#comments", 1), []);
assert.deepEqual(visit("", "#comments", 1), ["75", "82"]);
`
	if out, err := exec.Command("node", "-e", test).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestLargeDiscussion(t *testing.T) {
	s := testStore(t)
	a, err := newApp(s, "https://example.test")
	must(t, err)
	founder(t, s, "writer")
	now := time.Now().Unix()
	story := &item{content: content{Title: "Large discussion"}}
	_, err = s.insert(story, "writer", "", "", now)
	must(t, err)
	// Each comment expands to nearly 20 KB when escaped. Cross the
	// cache boundary mid-comment and finish at an exact batch boundary.
	const replies = 2 * threadBatch
	for i := 1; i <= replies; i++ {
		body := strings.Repeat("&", 3950) + " end of reply " + num(int64(i))
		_, err = s.insert(&item{Root: story.ID, Parent: story.ID, content: content{Text: body}}, "writer", "", "", now)
		must(t, err)
	}
	w := getPage(t, a, story.Permalink(), 200, nil)
	html := w.Body.String()
	top, _, ok := strings.Cut(html, `<section class="comments"`)
	beforeStory, _, lead := strings.Cut(top, `<section class="lead">`)
	if !ok || !lead || !strings.Contains(beforeStory, `id="share-menu"`) ||
		!strings.Contains(beforeStory, `<script src="/static/controls.js?`) {
		t.Fatal("thread controls must initialize before the comments stream")
	}
	if len(html) <= maxCachedPage || strings.Count(html, "end of reply ") != replies ||
		!strings.Contains(html, "end of reply "+num(replies)) || !strings.Contains(html, "</html>") ||
		strings.Contains(html, `class="pager"`) || a.cache.size != 0 {
		t.Fatal("oversized discussion was incomplete or cached", len(html), a.cache.size)
	}
}
