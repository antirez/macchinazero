package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/gomodule/redigo/redis"
)

func TestRolePageVariants(t *testing.T) {
	s, now, key := moderatorFixture(t)
	q := authorRequest(t, s, "alice", now)
	must(t, q.login("alice", key))
	cookie := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	_, err := s.adminDecision("nominate", now, "alice", "music", "david", 0)
	must(t, err)
	_, err = s.adminDecision("approve", now, "bruno", "music", "david", 1)
	must(t, err)
	for _, tc := range []struct{ path, query, action string }{
		{"/admins", "name=elena", "nominate"},
		{"/admins", "name=david&remove=1", "remove"},
		{"/founders", "name=elena", "nominate"},
		{"/founders", "name=bruno&remove=1", "remove"},
		{"/founders", "resign=1", "resign"},
	} {
		base := tc.path + "?sub=music"
		html := getPage(t, q.app, base+"&"+tc.query, 200, cookie).Body.String()
		if !strings.Contains(html, `class="role-review"`) ||
			!strings.Contains(html, `action="`+tc.path+`"`) ||
			!strings.Contains(html, `name="action" value="`+tc.action+`"`) ||
			!strings.Contains(html, `href="`+base+`">Cancel</a>`) ||
			strings.Contains(html, `class="role-change"`) {
			t.Errorf("incorrect confirmation controls for %s&%s", base, tc.query)
		}
	}
	for _, query := range []string{"elected=alice", "closed=1", "removed=1"} {
		html := getPage(t, q.app, "/founders?sub=music&"+query, 200, cookie).Body.String()
		if !strings.Contains(html, `role="status"`) || !strings.Contains(html, `class="role-roster"`) {
			t.Errorf("missing result or roster for %s", query)
		}
	}
	for _, path := range []string{"/admins", "/founders"} {
		base := path + "?sub=music"
		for query, status := range map[string]int{"name=alice": 400, "name=unknown": 404} {
			html := getPage(t, q.app, base+"&"+query, status, cookie).Body.String()
			if !strings.Contains(html, `role="alert"`) || !strings.Contains(html, `href="`+base+`"`) ||
				strings.Contains(html, `name="action" value="nominate"`) {
				t.Errorf("invalid role review for %s&%s", base, query)
			}
		}
		for _, invalid := range []string{base + "&sub=home", path + "?sub=missing", path + "?name=elena"} {
			html := getPage(t, q.app, invalid, 404, cookie).Body.String()
			if strings.Contains(html, `class="panel role-page"`) {
				t.Errorf("exposed role page on %s", invalid)
			}
		}
	}
}

func TestCommunityElections(t *testing.T) {
	s, now, key := moderatorFixture(t)
	member := func(name string) *request { return authorRequest(t, s, name, now) }
	alice, bruno, carol, david := member("alice"), member("bruno"), member("carol"), member("david")
	operator := member("operator")
	form := func(q *request, sub, action string, target *request, round string) url.Values {
		return url.Values{"scope": {q.RoleScope(sub)}, "sub": {sub}, "name": {target.viewer()},
			"serial": {num(target.User.Serial)}, "round": {round}, "action": {action}, "key": {key}, "confirm": {q.viewer()}}
	}
	act := func(q *request, sub, action string, target *request, round string) {
		t.Helper()
		q.w = httptest.NewRecorder()
		must(t, q.post("/founders", form(q, sub, action, target, round)))
	}
	if !alice.User.CanModerate("music") || alice.User.CanModerate("") || !operator.User.CanModerate("music") {
		t.Fatal("wrong moderation scope")
	}
	_, err := s.run(changeElection, "nominate", now, "operator", operator.User.keyHash, "david", david.User.Serial, 0, operator.founderMarker("music", "1"), "music")
	refused(t, err)
	act(alice, "music", "nominate", david, "0")
	act(alice, "home", "nominate", david, "0")
	tampered := form(alice, "music", "yes", david, "1")
	tampered.Set("sub", "home")
	refused(t, alice.post("/founders", tampered))
	tampered.Del("sub")
	refused(t, alice.post("/founders", tampered))
	refused(t, alice.post("/founders", form(alice, "missing", "nominate", david, "0")))
	if alice.founderMarker("music", "1") == alice.founderMarker("home", "1") {
		t.Fatal("cross-community marker")
	}

	login := func(q *request) *http.Cookie {
		q.w = httptest.NewRecorder()
		must(t, q.login(q.viewer(), key))
		return q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	}
	dCookie, aCookie := login(david), login(alice)
	view := func(path string, c *http.Cookie) string {
		return getPage(t, david.app, path, 200, c).Body.String()
	}
	header, _, _ := strings.Cut(view("/", dCookie), "</header>")
	for _, sub := range []string{"music", "home"} {
		if !strings.Contains(header, `href="/founders?sub=`+sub+`"`) {
			t.Fatal("missed invitation", sub)
		}
	}
	if !strings.Contains(view("/s/music", aCookie), ">Manage founders</a>") ||
		!strings.Contains(view("/founders?sub=music", aCookie), `href="/submit?sub=music"`) ||
		!strings.Contains(view("/founders?sub=music", dCookie), "Your founder nomination for /music") {
		t.Fatal("lost the current community")
	}
	act(david, "music", "accept", david, "1")
	act(alice, "music", "yes", david, "1")
	act(bruno, "music", "yes", david, "1")
	act(carol, "music", "no", david, "1")
	u := member("david").User
	if !u.FounderOf("music") || !u.CanModerate("music") || u.CanModerate("home") || u.Mod || u.Founder {
		t.Fatal("local role leaked")
	}
	if !strings.Contains(view("/", dCookie), "nominated as a founder of /home") {
		t.Fatal("other invitation was lost")
	}
	account := view("/account", dCookie)
	if strings.Contains(account, `href="/founders?sub=music"`) || !strings.Contains(account, "Your nomination for /home") {
		t.Fatal("account shortcuts should show invitations without listing every founding role")
	}
	if !strings.Contains(view("/modlog?sub=music", nil), "became a founder of /music") ||
		strings.Contains(view("/modlog", nil), "david") {
		t.Fatal("wrong outcome log")
	}
	act(david, "home", "decline", david, "1")
	act(alice, "music", "remove", david, "1")
	refused(t, david.post("/founders", form(david, "music", "yes", david, "2")))
	act(alice, "music", "yes", david, "2")
	act(bruno, "music", "yes", david, "2")
	result, err := s.run(changeElection, "finish", now+7*86400)
	must(t, err)
	if result != "removed" || member("david").User.CanModerate("music") {
		t.Fatal("local removal failed")
	}
	act(alice, "music", "resign", alice, "2")
	if member("alice").User.CanModerate("music") || !member("alice").User.FounderOf("home") {
		t.Fatal("resignation crossed scopes")
	}
	refused(t, bruno.post("/founders", form(bruno, "music", "remove", carol, "3")))
	rows, err := (&page{request: bruno}).communityRows("music")
	must(t, err)
	if !slices.Equal(rows[0].Originals, []string{"alice", "bruno", "carol"}) || !slices.Equal(rows[0].Founders, []string{"bruno", "carol"}) {
		t.Fatal("historical credit changed or granted authority")
	}
}

func TestHomeFounderInLocalVote(t *testing.T) {
	s, now, key := moderatorFixture(t)
	secret := founder(t, s, "overseer")
	q := authorRequest(t, s, "overseer", now)
	must(t, q.login("overseer", secret))
	cookie := q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	const path = "/founders?sub=music"
	getPage(t, q.app, path, 404, cookie)
	target := q.User
	vote := func(name, op string, round int64) error {
		t.Helper()
		who := authorRequest(t, s, name, now)
		_, err := s.run(changeElection, op, now, name, who.User.keyHash, target.Name, target.Serial, round, who.founderMarker("music", num(round)), "music")
		return err
	}
	must(t, vote("alice", "nominate", 0))
	html := getPage(t, q.app, path, 200, cookie).Body.String()
	if !strings.Contains(html, "Accept nomination") || strings.Contains(html, "Cast anonymous vote") {
		t.Fatal("Home founder received a local vote")
	}
	refused(t, vote("overseer", "yes", 1))
	must(t, vote("overseer", "accept", 1))
	for _, name := range []string{"alice", "bruno", "carol"} {
		must(t, vote(name, "yes", 1))
	}
	must(t, vote("overseer", "resign", 1))
	u, err := s.session(cookie.Value)
	must(t, err)
	if u == nil || !u.account.Mod || !u.account.CanModerate("music") || u.account.FounderOf("music") {
		t.Fatal("local resignation changed Home authority")
	}
	// Rotation withdraws local consent, even for simultaneous invitations.
	member := authorRequest(t, s, "david", now)
	target = member.User
	must(t, vote("alice", "nominate", 2))
	must(t, vote("david", "accept", 3))
	_, err = s.run(accounts, "rotate", now, "david", digest(key), digest(token()))
	must(t, err)
	n, err := redis.Int(s.do("EXISTS", s.prefix+"founder-election:music", s.prefix+"founder-invites:david", s.prefix+"founder-due"))
	must(t, err)
	if n != 0 {
		t.Fatal("key change left a live consent")
	}
}

func TestAdminMajority(t *testing.T) {
	s, now, key := moderatorFixture(t)
	var names []string
	for i := 0; i < 10; i++ {
		name := fmt.Sprintf("voter%d", i)
		names = append(names, name)
		_, err := s.run(accounts, "register", now, name, digest(key), token(), name, name, 192)
		must(t, err)
		op := "back"
		if i == 0 {
			op = "propose"
		}
		_, err = s.run(communities, op, now, name, "ten", 9)
		must(t, err)
	}
	vote := func(user, action string, v int) error {
		_, err := s.adminDecision(action, now, user, "ten", "david", v)
		return err
	}
	for i, op := range []string{"nominate", "remove"} {
		start := i * 2
		must(t, vote(names[0], op, start))
		refused(t, vote(names[0], "approve", start+1))
		refused(t, vote("operator", "approve", start+1))
		refused(t, vote("david", "approve", start+1))
		for j := 1; j < 5; j++ {
			must(t, vote(names[j], "approve", start+1))
		}
		before, err := s.lookup("david")
		must(t, err)
		if before.CanModerate("ten") != (i == 1) {
			t.Fatal("five of ten changed a role")
		}
		must(t, vote(names[5], "approve", start+1))
		after, err := s.lookup("david")
		must(t, err)
		if after.CanModerate("ten") != (i == 0) || after.FounderOf("ten") || after.CanModerate("") {
			t.Fatal("six of ten failed to change only the admin role")
		}
	}
}

func TestFounderUpgrade(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	for _, sub := range []string{"music", "home"} {
		_, err := s.do("DEL", s.prefix+"team:"+sub)
		must(t, err)
		for _, name := range []string{"alice", "bruno", "carol"} {
			_, err := s.do("HDEL", s.prefix+"u:"+name, "mod:"+sub)
			must(t, err)
		}
	}
	_, err := s.do("HSET", s.prefix+"ballots:music", "alice", "bruno:bruno:2000000000")
	must(t, err)
	_, err = s.do("HSET", s.prefix+"u:david", "mod:music", 1)
	must(t, err)
	_, err = s.do("ZADD", s.prefix+"mods:music", now, "david")
	must(t, err)
	must(t, s.upgrade(founderUpgrade))
	q := authorRequest(t, s, "alice", now)
	b, err := (&page{request: q}).adminBoard("music")
	must(t, err)
	if !b.CanVote || len(b.Founders) != 3 || !slices.Equal(b.Names, []string{"david"}) || len(b.Pending) != 0 {
		t.Fatal("bad role migration")
	}
	_, err = s.run(changeElection, "resign", now, "alice", q.User.keyHash, "alice", q.User.Serial, 0, "", "music")
	must(t, err)
	must(t, s.upgrade(founderUpgrade))
	u, err := s.lookup("alice")
	must(t, err)
	if u.CanModerate("music") || !u.FounderOf("home") {
		t.Fatal("restart re-granted resigned role")
	}
}

func TestLocalAdminAfterHomePromotion(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	decide := func(action string, version int) {
		t.Helper()
		_, err := s.adminDecision(action, now, "alice", "music", "david", version)
		must(t, err)
		_, err = s.adminDecision("approve", now, "bruno", "music", "david", version+1)
		must(t, err)
	}
	decide("nominate", 0)
	david := authorRequest(t, s, "david", now)
	op := authorRequest(t, s, "operator", now)
	_, err := s.run(changeElection, "nominate", now, "operator", op.User.keyHash, "david", david.User.Serial, 0, op.founderMarker("", "1"))
	must(t, err)
	_, err = s.run(changeElection, "accept", now, "david", david.User.keyHash, "david", david.User.Serial, 1, "")
	must(t, err)
	// The community can still end the local grant, independently of Home.
	decide("remove", 2)
	u, err := s.lookup("david")
	must(t, err)
	if !u.FounderOf("") || !u.CanModerate("music") || slices.Contains(u.Moderates, "music") {
		t.Fatal("removing an admin changed Home authority or left a local grant")
	}
}
