package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func moderatorFixture(t *testing.T) (*store, int64, string) {
	t.Helper()
	s := testStore(t)
	now := time.Now().Unix()
	founder(t, s, "operator")
	key := token()
	for _, name := range []string{"alice", "bruno", "carol", "david", "elena"} {
		_, err := s.run(accounts, "register", now, name, digest(key), token(), name, name, 192)
		must(t, err)
	}
	for _, sub := range []string{"music", "home"} {
		for i, op := range []string{"propose", "back", "back"} {
			_, err := s.run(communities, op, now, []string{"alice", "bruno", "carol"}[i], sub, 2)
			must(t, err)
		}
	}
	return s, now, key
}

func TestAdminRoutes(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	q := authorRequest(t, s, "alice", now)
	for _, query := range []string{"", "?sub=", "?sub=music&name=david&remove=1"} {
		w := getPage(t, q.app, "/moderators"+query, http.StatusPermanentRedirect, nil)
		if got := w.Header().Get("Location"); got != "/admins"+query {
			t.Fatalf("unexpected admin redirect %q", got)
		}
		w = getPage(t, q.app, "/admins"+query, http.StatusSeeOther, nil)
		if got := w.Header().Get("Location"); got != "/login?next="+url.QueryEscape("/admins"+query) {
			t.Fatalf("unexpected login redirect %q", got)
		}
	}
	// A form left open before the rename should still work in its original scope.
	form := url.Values{"sub": {"music"}, "scope": {q.RoleScope("music")}, "name": {"david"}, "version": {"0"}, "action": {"nominate"}}
	must(t, q.post("/moderators", form))
	if got := q.w.Header().Get("Location"); got != "/admins?sub=music" {
		t.Fatalf("unexpected redirect after nomination %q", got)
	}
	q = authorRequest(t, s, "bruno", now)
	form.Set("action", "approve")
	form.Set("version", "1")
	form.Set("scope", q.RoleScope("music"))
	must(t, q.post("/admins", form))
	u, err := s.lookup("david")
	must(t, err)
	if !u.CanModerate("music") || u.CanModerate("") {
		t.Fatal("wrong role after approving a legacy nomination")
	}
}

func TestHomeFounderRoster(t *testing.T) {
	s, now, key := moderatorFixture(t)
	q := authorRequest(t, s, "elena", now)
	must(t, q.login("elena", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	roster := func(sub string) string {
		t.Helper()
		html := getPage(t, q.app, "/admins?sub="+sub, 200, session).Body.String()
		_, rows, found := strings.Cut(html, "<h2>Appointed admins")
		if !found {
			t.Fatal("missing moderator roster")
		}
		return rows
	}
	const link = `href="/u/operator"`
	if home := roster(""); !strings.Contains(home, link) || !strings.Contains(home, "Home founders") {
		t.Fatal("Home should show the site founder even without local appointments")
	}
	if strings.Contains(roster("music"), link) {
		t.Fatal("site founder appeared as a local moderator")
	}
	_, err := s.do("DEL", s.prefix+"site-founders")
	must(t, err)
	must(t, s.indexMembers(strings.NewReader(s.prefix+"u:operator\n"+s.prefix+"u:alice\n")))
	_, err = s.adminDecision("nominate", now, "operator", "", "david", 0)
	must(t, err)
	if home := roster(""); strings.Count(home, link) != 1 || !strings.Contains(home, `href="/u/david"`) || strings.Contains(home, `href="/u/alice"`) {
		t.Fatal("incorrect Home roster after reindexing")
	}
	_, err = s.do("HSET", s.prefix+"u:operator", "mod", 0)
	must(t, err)
	if strings.Contains(roster(""), link) {
		t.Fatal("inactive site founder still listed")
	}
}

func TestModeratorVotes(t *testing.T) {
	s, now, key := moderatorFixture(t)
	role := func(user, op, target string, version int) error {
		_, err := s.adminDecision(op, now, user, "music", target, version)
		return err
	}
	check := func(want bool) {
		t.Helper()
		u, err := s.lookup("david")
		must(t, err)
		if u.CanModerate("music") != want || u.CanModerate("") || u.CanModerate("home") || u.Mod || u.Founder {
			t.Fatal("wrong community scope")
		}
	}
	_, err := s.adminDecision("nominate", now, "operator", "missing", "david", 0)
	refused(t, err)
	refused(t, role("alice", "nominate", "alice", 0))
	refused(t, role("elena", "nominate", "david", 0))
	must(t, role("alice", "nominate", "david", 0))
	refused(t, role("alice", "approve", "david", 1))
	refused(t, role("elena", "approve", "david", 1))
	refused(t, role("bruno", "approve", "david", 0))
	check(false)
	q := authorRequest(t, s, "bruno", now)
	must(t, q.login("bruno", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	art := "z" + strings.Repeat("25ae", 64)
	_, err = s.do("HSET", s.prefix+"u:david", "avatar", art)
	must(t, err)
	if home := getPage(t, q.app, "/", 200, session).Body.String(); !strings.Contains(home, `href="/admins?sub=music"`) {
		t.Fatal("missing admin vote link")
	}
	page := getPage(t, q.app, "/admins?sub=music", 200, session).Body.String()
	if !strings.Contains(page, "1/2 approvals") || !strings.Contains(page, "Approve appointment") ||
		!strings.Contains(page, string(avatar("david", art))) || strings.Contains(page, "Admin vote in ") {
		t.Fatal("founder cannot see pending nomination")
	}
	member := authorRequest(t, s, "elena", now)
	must(t, member.login("elena", key))
	cookie := member.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	roster := func() string { return getPage(t, member.app, "/admins?sub=music", 200, cookie).Body.String() }
	if html := roster(); strings.Contains(html, "david") || strings.Contains(html, `action="/admins"`) || strings.Contains(html, "Review reports") {
		t.Fatal("ordinary member can see a pending nomination or admin controls")
	}
	must(t, role("alice", "withdraw", "david", 1))
	must(t, role("carol", "approve", "david", 1))
	check(false)
	must(t, role("bruno", "approve", "david", 1))
	check(true)
	if html := roster(); !strings.Contains(html, string(avatar("david", art))) || strings.Contains(html, "remove=1") {
		t.Fatal("ordinary member should see the appointed admin without removal controls")
	}
	// A local admin cannot propose, approve, remove or cancel. Home
	// oversight also confers no vote on a local role.
	refused(t, role("david", "nominate", "elena", 2))
	refused(t, role("operator", "remove", "david", 2))
	must(t, role("bruno", "nominate", "elena", 2))
	refused(t, role("david", "approve", "elena", 3))
	refused(t, role("david", "cancel", "elena", 3))
	refused(t, role("carol", "cancel", "elena", 3))
	must(t, role("bruno", "cancel", "elena", 3))
	must(t, role("bruno", "remove", "david", 4))
	check(true)
	refused(t, role("david", "approve", "david", 5))
	must(t, role("carol", "approve", "david", 5))
	check(false)
	refused(t, role("bruno", "approve", "david", 1))
	must(t, role("alice", "nominate", "david", 6))
	// Same candidate, different proposal. An open tab cannot approve it by mistake.
	refused(t, role("bruno", "approve", "david", 1))
	now += 7 * 86400
	refused(t, role("bruno", "approve", "david", 7))
	check(false)
}

func TestModeratorScope(t *testing.T) {
	s, now, key := moderatorFixture(t)
	post := func(sub string, root int64) *item {
		it := &item{Sub: sub, Root: root, Parent: root, content: content{Title: "Story", Text: "Post " + sub}}
		_, err := s.insert(it, "operator", "", "", now)
		must(t, err)
		return it
	}
	main, music, home := post("", 0), post("music", 0), post("home", 0)
	a, b := post("", main.ID), post("music", music.ID)
	for _, it := range []*item{a, b} {
		_, err := s.run(moderate, "report", now, "carol", it.ID, 1, false, "spam")
		must(t, err)
	}
	// The initial queue upgrade preserves report order and separates Home
	// from an actual community named /home.
	_, err := s.do("DEL", s.prefix+"check:", s.prefix+"check:music")
	must(t, err)
	must(t, s.upgrade(reviewUpgrade))
	must(t, s.upgrade(reviewUpgrade))
	_, err = s.adminDecision("nominate", now, "alice", "", "david", 0)
	refused(t, err)
	_, err = s.adminDecision("nominate", now, "operator", "", "david", 0)
	must(t, err)
	q := authorRequest(t, s, "david", now)
	must(t, q.login("david", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	view := func(path string) string { return getPage(t, q.app, path, 200, session).Body.String() }
	if !q.User.CanModerate("") || !q.User.CanModerate("home") || q.User.Mod || q.User.Founder {
		t.Fatal("Home moderation must travel without founder authority")
	}
	if !strings.Contains(view("/review"), "id=\"c"+num(a.ID)+"\"") || !strings.Contains(view("/review"), "Post music") {
		t.Fatal("wrong reports in Home queue")
	}
	view("/review?sub=music")
	view("/review?id=" + num(b.ID))
	if !strings.Contains(view("/review?id="+num(main.ID)), "Only Home founders can merge across communities.") {
		t.Fatal("missing merge restriction for Home admin")
	}
	getPage(t, q.app, "/privacy/requests", 404, session)
	if !strings.Contains(view(music.Permalink()), "mod-link") || !strings.Contains(view(main.Permalink()), "mod-link") {
		t.Fatal("wrong moderation links")
	}
	_, err = s.run(moderate, "keep", now, "david", b.ID, "")
	must(t, err)
	_, err = s.run(moderate, "pin", now, "david", home.ID, "top:home", 0, 0)
	must(t, err)
	_, err = s.run(moderate, "merge", now, "david", main.ID, "", music.ID)
	refused(t, err)
	_, err = s.run(profileChange, "lock", "david", "elena", "", "", "0")
	refused(t, err)
	_, err = s.run(avatarChange, "lock", "david", "elena", "", "")
	refused(t, err)
	_, err = s.adminDecision("nominate", now, "david", "music", "elena", 0)
	refused(t, err)
	_, err = s.run(moderate, "keep", now, "david", a.ID, "")
	must(t, err)
	if strings.Contains(view("/review"), "Post ") {
		t.Fatal("resolved report remained in queue")
	}
	_, err = s.adminDecision("remove", now, "operator", "", "david", 1)
	must(t, err)
	refused(t, q.decide(url.Values{"decision": {"remove"}, "id": {num(main.ID)}}))
	getPage(t, q.app, "/review", 404, session)
}

func TestHomeAdminExplanations(t *testing.T) {
	s, now, key := moderatorFixture(t)
	// Alice is also a founder of /music and /home. Neither is the Home site.
	_, err := s.adminDecision("nominate", now, "operator", "", "alice", 0)
	must(t, err)
	login := func(name string) *http.Cookie {
		q := authorRequest(t, s, name, now)
		must(t, q.login(name, key))
		return q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	}
	home, local := login("alice"), login("bruno")
	app := authorRequest(t, s, "david", now).app
	page := func(path string, session *http.Cookie) string {
		t.Helper()
		return getPage(t, app, path, 200, session).Body.String()
	}
	profile := page("/u/alice", nil)
	for _, want := range []string{`title="Home admin"`, "and all communities", "Local roles", `href="/s/music"`, `href="/s/home"`} {
		if !strings.Contains(profile, want) {
			t.Errorf("missing %q on a profile with both roles", want)
		}
	}
	if strings.Contains(page("/u/bruno", nil), "and all communities") {
		t.Fatal("a founder of /home was described as a site-wide moderator")
	}
	if !strings.Contains(page("/admins", home), "site-wide bans") || !strings.Contains(page("/admins?sub=music", local), "Home admins and founders can also moderate here") {
		t.Fatal("missing Home moderation scope on the admin rosters")
	}
	for _, tc := range []struct{ name, message string }{
		{"carol", "Ask a Home admin or founder"},
		{"alice", "Only a Home founder can issue a card"},
		{"operator", "Home founders can’t receive cards"},
	} {
		body := page("/cards?sub=music&name="+tc.name, local)
		if !strings.Contains(body, tc.message) || strings.Contains(body, "case-issue") {
			t.Errorf("wrong staff guidance for %s", tc.name)
		}
	}
	if !strings.Contains(page("/cards?sub=music&name=bruno", home), "case-issue") {
		t.Fatal("Home admin cannot open a local moderator's card form")
	}
}

func TestReviewAlert(t *testing.T) {
	s, now, key := moderatorFixture(t)
	login := func(name, secret string) *http.Cookie {
		t.Helper()
		q := authorRequest(t, s, name, now)
		must(t, q.login(name, secret))
		return q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	}
	_, err := s.do("HSET", s.prefix+"u:david", "mod:home", 1, "mod:music", 1)
	must(t, err)
	local := login("david", key)
	reader := login("elena", key)
	admin := login("reviewer", founder(t, s, "reviewer"))
	q := authorRequest(t, s, "operator", now)
	page := func(session *http.Cookie, path, url, count string) string {
		t.Helper()
		body := getPage(t, q.app, path, 200, session).Body.String()
		header, _, _ := strings.Cut(body, "</header>")
		const alert = `class="review-alert"`
		if url == "" {
			if strings.Contains(header, alert) {
				t.Fatalf("unexpected review alert on %s", path)
			}
		} else if !strings.Contains(header, alert+` href="`+url+`"`) || !strings.Contains(header, count+" to check") {
			t.Fatalf("missing %q alert linking to %s on %s", count, url, path)
		}
		_, footer, ok := strings.Cut(body, `<footer id="footer">`)
		footer, _, _ = strings.Cut(footer, "</footer>")
		if !ok || strings.Contains(footer, "/review") || strings.Contains(footer, "/replies") || strings.Contains(footer, "/saved") {
			t.Fatal("footer should contain only public links and controls")
		}
		return body
	}
	report := func(sub string, comment bool) int64 {
		t.Helper()
		story := &item{Sub: sub, content: content{Title: "Story"}}
		_, err := s.insert(story, "operator", "", "", now)
		must(t, err)
		target := story
		if comment {
			target = &item{Root: story.ID, Parent: story.ID, content: content{Text: "Reply"}}
			_, err = s.insert(target, "operator", "", "", now)
			must(t, err)
		}
		for i, who := range []string{"alice", "bruno", "carol"} {
			_, err = s.run(moderate, "report", now, who, target.ID, 3, false, "spam")
			must(t, err)
			if sub == "music" && i < 2 {
				page(local, "/", "", "")
			}
		}
		return target.ID
	}
	for _, session := range []*http.Cookie{nil, reader, local, admin} {
		_, footer, _ := strings.Cut(page(session, "/", "", ""), `<footer id="footer">`)
		_, after, linked := strings.Cut(footer, `href="/admins">Admins</a>`)
		if linked != (session != nil) || linked && !strings.Contains(after, `href="/modlog"`) {
			t.Fatal("Home admins link should precede the moderation log for signed-in users only")
		}
	}
	music := report("music", true)
	page(nil, "/", "", "")
	page(reader, "/", "", "")
	body, _, _ := strings.Cut(page(reader, "/account", "", ""), "</main>")
	if strings.Contains(body, "<h2>Moderation</h2>") || strings.Contains(body, ">Admins</a>") {
		t.Fatal("ordinary member has moderation shortcuts on their account")
	}
	if body := page(reader, "/s/music", "", ""); !strings.Contains(body, `href="/admins?sub=music"`) || strings.Contains(body, `href="/admins"`) {
		t.Fatal("community page should link to its own admins")
	}
	page(local, "/following", "/review?sub=music", "1 item")
	account, _, _ := strings.Cut(page(local, "/account", "/review?sub=music", "1 item"), "</main>")
	if !strings.Contains(account, `href="/review?sub=music">Review reports (1)</a>`) ||
		!strings.Contains(account, ">Admins</a>") || strings.Contains(account, ">Home founders</a>") {
		t.Fatal("incorrect account shortcuts for an appointed admin")
	}
	for _, link := range []string{"/saved", "/replies", "/review?sub=music"} {
		if !strings.Contains(account, `href="`+link+`"`) {
			t.Fatalf("missing account link %s", link)
		}
	}
	report("home", false) // The separate /home community is also local.
	main := report("", false)
	page(admin, "/", "/review", "3 items")
	if body := page(admin, "/account", "/review", "3 items"); !strings.Contains(body, `href="/review">Review reports (3)</a>`) ||
		!strings.Contains(body, `href="/founders">Home founders</a>`) {
		t.Fatal("missing Home founder shortcuts or combined report count")
	}
	queue := page(local, "/review?sub=home", "", "")
	if !strings.Contains(queue, "2 items to check") || !strings.Contains(queue, "/home (1)") ||
		!strings.Contains(queue, `href="/review?sub=music">/music (1)`) || strings.Contains(queue, `href="/review?sub="`) ||
		strings.Contains(queue, "All communities") || strings.Contains(queue, "Home (1)") {
		t.Fatal("missing per-community counts in the review queue")
	}
	all := page(admin, "/review", "", "")
	for _, want := range []string{"3 items to check", `aria-current="page">All communities`,
		`href="/review?sub=">Home (1)`, `href="/review?sub=home">/home (1)`, `href="/review?sub=music">/music (1)`,
		`href="/review?id=` + num(main) + `">Moderate</a>`, `href="/review?id=` + num(music) + `">Moderate</a>`, "View in context", "Reply", "Spam or advertising × 3"} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in combined review queue", want)
		}
	}
	for _, unexpected := range []string{`href="/review"`, `action="/vote"`, `action="/comment"`, `class="score"`, `class="save-share"`, `data-react`, `data-composer`} {
		if strings.Contains(all, unexpected) {
			t.Errorf("unexpected %q in review queue", unexpected)
		}
	}
	scoped := page(admin, "/review?sub=", "", "")
	if !strings.Contains(scoped, `href="/review">All communities`) || !strings.Contains(scoped, `name="sub" value=""`) ||
		!strings.Contains(scoped, `aria-current="page">Home (1)`) || !strings.Contains(scoped, `href="/review?sub=music">/music (1)`) {
		t.Fatal("scoped review should link back to all communities and preserve Home on Keep")
	}
	must(t, q.decide(url.Values{"decision": {"keep"}, "id": {num(main)}, "sub": {""}}))
	if got := q.w.Header().Get("Location"); got != "/review?sub=" {
		t.Fatalf("Keep left Home queue for %s", got)
	}
	empty := page(admin, "/review?sub=", "", "")
	if !strings.Contains(empty, `aria-current="page">Home</strong>`) || !strings.Contains(empty, "No items to check") {
		t.Fatal("cleared queue lost its active filter")
	}
	page(local, "/s/music", "/review?sub=home", "2 items")
	_, err = s.run(moderate, "remove", now, "david", music, "")
	must(t, err)
	page(local, "/review", "", "")
	page(admin, "/", "/review", "1 item")
}

func TestFounderReviewFiltersAcrossPages(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	key := founder(t, s, "reviewer")
	q := authorRequest(t, s, "reviewer", now)
	must(t, q.login("reviewer", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	// Put the only /music item beyond both the first page and the first
	// batch of queue lookups. Seed the queues directly to skip daily limits.
	for i := 1; i <= 129; i++ {
		sub := ""
		if i == 129 {
			sub = "music"
		}
		story := &item{Sub: sub, content: content{Title: "Reported story"}}
		_, err := s.insert(story, "operator", "", "", now)
		must(t, err)
		for _, k := range []string{"check", "check:" + sub} {
			_, err = s.do("ZADD", s.prefix+k, i, story.ID)
			must(t, err)
		}
	}
	for _, path := range []string{"/review", "/review?page=6", "/review?sub=music"} {
		html := getPage(t, q.app, path, 200, session).Body.String()
		if !strings.Contains(html, "Home (128)") || !strings.Contains(html, "/music (1)") || !strings.Contains(html, "129 items to check") {
			t.Fatalf("incomplete review filters on %s", path)
		}
	}
}

func TestModeratorBadgesAndRetirement(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	role := func(actor, op, target string, v int) error {
		_, err := s.adminDecision(op, now, actor, "music", target, v)
		return err
	}
	story := &item{Sub: "music", content: content{Title: "One"}}
	_, err := s.insert(story, "david", "", "", now)
	must(t, err)
	_, err = s.do("DEL", s.prefix+"cool:story:david")
	must(t, err)
	other := &item{Sub: "home", content: content{Title: "Two"}}
	_, err = s.insert(other, "david", "", "", now)
	must(t, err)
	must(t, role("alice", "nominate", "david", 0))
	must(t, role("carol", "approve", "david", 1))
	items, err := s.items([]int64{story.ID, other.ID}, "")
	must(t, err)
	if !items[0].Mod || items[1].Mod {
		t.Fatal("badge leaked across communities")
	}
	must(t, role("alice", "nominate", "elena", 2))
	for _, name := range []string{"alice", "david"} {
		u, err := s.lookup(name)
		must(t, err)
		must(t, s.retireAccount(u, now, ""))
		drainDeletion(t, s, now)
	}
	refused(t, role("bruno", "approve", "elena", 3))
	for _, key := range []string{"mods:music", "ballots:music"} {
		n, err := redis.Int(s.do("EXISTS", s.prefix+key))
		must(t, err)
		if n != 0 {
			t.Fatal("retained retired member", key)
		}
	}
}

func TestModeratorQueueAfterMerge(t *testing.T) {
	s, now, key := moderatorFixture(t)
	run := func(sc *redis.Script, args ...any) {
		t.Helper()
		_, err := s.run(sc, args...)
		must(t, err)
	}
	for i, sub := range []string{"music", "home"} {
		_, err := s.adminDecision("nominate", now, "alice", sub, "david", 0)
		must(t, err)
		_, err = s.adminDecision("approve", now, "carol", sub, "david", 1)
		must(t, err)
		root := &item{Sub: sub, content: content{Title: sub}}
		_, err = s.insert(root, "operator", "", "", now)
		must(t, err)
		if root.ID != int64(i+1) {
			t.Fatal("unexpected story id")
		}
	}
	reply := &item{Root: 1, Parent: 1, content: content{Text: "Review this"}}
	_, err := s.insert(reply, "operator", "", "", now)
	must(t, err)
	run(moderate, "report", now, "bruno", reply.ID, 1, false, "spam")
	q := authorRequest(t, s, "david", now)
	must(t, q.login("david", key))
	session := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	inQueue := func(sub string) bool {
		html := getPage(t, q.app, "/review?sub="+sub, 200, session).Body.String()
		return strings.Contains(html, "Review this") && strings.Contains(html, "Spam or advertising")
	}
	if !inQueue("music") || inQueue("home") {
		t.Fatal("wrong queue before merge")
	}
	// Being a moderator in both places still doesn't authorize moving a
	// discussion between two distinct communities.
	_, err = s.run(moderate, "merge", now, "david", 1, "", 2)
	refused(t, err)
	run(moderate, "merge", now, "operator", 1, "", 2)
	must(t, s.finishModeration())
	if inQueue("music") || !inQueue("home") {
		t.Fatal("wrong queue after merge")
	}
	run(moderate, "remove", now, "david", 2, "")
	must(t, s.finishModeration())
	for _, k := range []string{"check", "check:music", "check:home"} {
		n, err := redis.Int(s.do("ZCARD", s.prefix+k))
		must(t, err)
		if n != 0 {
			t.Fatal("report left behind", k)
		}
	}
}
