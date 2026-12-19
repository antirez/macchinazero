package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gomodule/redigo/redis"
)

func TestFounderBallot(t *testing.T) {
	s, now, memberKey := moderatorFixture(t)
	second := founder(t, s, "second")
	third := founder(t, s, "third")
	_, err := s.adminDecision("nominate", now, "operator", "", "david", 0)
	must(t, err)
	_, err = s.adminDecision("approve", now, "second", "", "david", 1)
	must(t, err)
	target, err := s.lookup("david")
	must(t, err)

	// Exercise the real page, invitation banner and access-key check.
	requestFor := func(name, key string) (*request, *http.Cookie) {
		t.Helper()
		q := authorRequest(t, s, name, now)
		must(t, q.login(name, key))
		return q, q.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	}
	proposer, proposerCookie := requestFor("second", second)
	voter, voterCookie := requestFor("third", third)
	candidate, candidateCookie := requestFor("david", memberKey)
	other, otherCookie := requestFor("alice", memberKey) // a community founder
	post := func(q *request, op, key, round string) error {
		q.w = httptest.NewRecorder()
		return q.post("/founders", url.Values{"sub": {""}, "scope": {q.RoleScope("")}, "name": {"david"}, "serial": {num(target.Serial)},
			"action": {op}, "key": {key}, "round": {round}})
	}
	refused(t, post(other, "nominate", memberKey, "0"))
	refused(t, post(proposer, "nominate", "wrong", "0"))
	must(t, post(proposer, "nominate", second, "0"))
	refused(t, post(proposer, "nominate", second, "1"))
	refused(t, post(proposer, "yes", second, "0"))
	refused(t, post(candidate, "yes", memberKey, "1"))
	refused(t, post(other, "yes", memberKey, "1"))
	refused(t, post(other, "accept", memberKey, "1"))
	refused(t, post(voter, "cancel", third, "1"))
	refused(t, post(voter, "finish", third, "1"))
	getPage(t, other.app, "/founders", 404, otherCookie)
	page := func(cookie *http.Cookie, path string) string {
		t.Helper()
		return getPage(t, proposer.app, path, 200, cookie).Body.String()
	}
	if strings.Contains(page(otherCookie, "/"), "/founders") || !strings.Contains(page(candidateCookie, "/"), "/founders") {
		t.Fatal("wrong nomination audience")
	}
	avatars := map[string]string{"david": "z" + strings.Repeat("25ae", 64), "operator": "z" + strings.Repeat("ae52", 64)}
	for name, art := range avatars {
		_, err = s.do("HSET", s.prefix+"u:"+name, "avatar", art)
		must(t, err)
	}
	before := page(voterCookie, "/founders")
	for name, art := range avatars {
		if !strings.Contains(before, string(avatar(name, art))) {
			t.Fatalf("missing custom avatar for %s", name)
		}
	}
	if !strings.Contains(before, "Awaiting acceptance") || !strings.Contains(before, "2 of 3 founders") {
		t.Fatal("missing acceptance state or quorum")
	}
	invite := page(candidateCookie, "/founders")
	if !strings.Contains(invite, "Accept nomination") || strings.Contains(invite, "Cast anonymous vote") ||
		strings.Contains(invite, "resign=1") || strings.Contains(invite, "remove=1") {
		t.Fatal("incorrect nominee controls")
	}
	must(t, post(proposer, "no", second, "1"))
	refused(t, post(proposer, "yes", second, "1"))
	if page(voterCookie, "/founders") != before || !strings.Contains(page(proposerCookie, "/founders"), "Vote recorded") {
		t.Fatal("private participation or vote leaked, or missing own receipt")
	}
	must(t, post(candidate, "accept", memberKey, "1"))
	if strings.Contains(page(candidateCookie, "/"), "/founders") || strings.Contains(page(proposerCookie, "/"), `class="review-alert" href="/founders"`) ||
		!strings.Contains(page(candidateCookie, "/account"), "/founders") {
		t.Fatal("responding should clear just the reminder")
	}
	if !strings.Contains(page(voterCookie, "/founders"), "Nomination accepted") {
		t.Fatal("founders cannot see acceptance")
	}
	must(t, post(voter, "yes", third, "1"))
	op := authorRequest(t, s, "operator", now)
	_, err = s.run(changeElection, "yes", now, "operator", op.User.keyHash, "david", target.Serial, 1, op.founderMarker("", "1"))
	must(t, err)
	u, err := s.lookup("david")
	must(t, err)
	if !u.Mod || !u.Founder || !u.CanModerate("music") || u.Balance != target.Balance || len(u.Moderates) != 0 {
		t.Fatal("promotion changed balance, duplicated a Home grant or did not give founder authority")
	}
	session, err := s.session(candidateCookie.Value)
	must(t, err)
	if session != nil {
		t.Fatal("pre-election session inherited site privileges")
	}
	log := page(voterCookie, "/modlog")
	if !strings.Contains(log, "became a founder of Home") || strings.Contains(log, "second") {
		t.Fatal("incorrect public result")
	}
	exists, err := redis.Bool(s.do("EXISTS", s.prefix+"founder-election"))
	must(t, err)
	if exists {
		t.Fatal("retained a closed ballot")
	}
}

func TestFounderDeadline(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	actor := authorRequest(t, s, "operator", now)
	member := authorRequest(t, s, "david", now)
	act := func(q *request, op string, round, at int64) (string, error) {
		return s.run(changeElection, op, at, q.viewer(), q.User.keyHash, member.viewer(),
			member.User.Serial, round, q.founderMarker("", num(round)))
	}
	check := func(want string) func(string, error) {
		return func(got string, err error) {
			t.Helper()
			must(t, err)
			if got != want {
				t.Fatalf("got %q, want %q", got, want)
			}
		}
	}
	const week = 7 * 86400
	check("open")(act(actor, "nominate", 0, now))
	_, err := act(actor, "yes", 1, now)
	refused(t, err) // the sole founder approved by nominating
	_, err = act(member, "accept", 1, now+week)
	refused(t, err)
	check("closed")(s.run(changeElection, "finish", now+week))
	now += week
	founder(t, s, "bravo")
	check("open")(act(actor, "nominate", 1, now))
	_, err = act(member, "accept", 1, now)
	refused(t, err) // stale tab, same username
	check("open")(act(member, "accept", 2, now))
	check("closed")(act(member, "decline", 2, now))
	check("open")(act(actor, "nominate", 2, now))
	check("open")(act(member, "accept", 3, now))
	check("closed")(s.run(changeElection, "finish", now+week)) // no implicit yes
	now += week

	founder(t, s, "charlie")
	b := authorRequest(t, s, "bravo", now)
	check("open")(act(actor, "nominate", 3, now))
	check("open")(act(member, "accept", 4, now))
	check("open")(act(actor, "yes", 4, now))
	check("open")(act(b, "yes", 4, now))
	check("idle")(s.run(changeElection, "finish", now+week-1))
	check("elected")(s.run(changeElection, "finish", now+week))
	check("idle")(s.run(changeElection, "finish", now+week))

	// With four founders, two votes in favor are insufficient even if
	// nobody votes against. Changing the candidate's key also cancels.
	now += week
	member = authorRequest(t, s, "elena", now)
	check("open")(act(actor, "nominate", 4, now))
	check("open")(act(member, "accept", 5, now))
	check("open")(act(actor, "yes", 5, now))
	check("open")(act(b, "yes", 5, now))
	check("closed")(s.run(changeElection, "finish", now+week))
	now += week
	check("open")(act(actor, "nominate", 5, now))
	check("open")(act(member, "accept", 6, now))
	_, err = s.run(accounts, "rotate", now, "elena", member.User.keyHash, digest(token()))
	must(t, err)
	check("idle")(s.run(changeElection, "finish", now+week))
}

func TestFounderChangesAndCap(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	nominee, err := s.lookup("david")
	must(t, err)
	vote := func(name, op string, round int) error {
		q := authorRequest(t, s, name, now)
		_, err := s.run(changeElection, op, now, name, q.User.keyHash, nominee.Name,
			nominee.Serial, round, q.founderMarker("", fmt.Sprint(round)))
		return err
	}
	founder(t, s, "bravo")
	must(t, vote("operator", "nominate", 0))
	must(t, vote("bravo", "yes", 1))
	u, err := s.lookup("bravo")
	must(t, err)
	must(t, s.retireAccount(u, now, ""))
	refused(t, vote("david", "accept", 1))

	for i := 1; i < founderLimit-1; i++ {
		founder(t, s, fmt.Sprintf("voter%d", i))
	}
	must(t, vote("operator", "nominate", 2))
	for i := 1; i < founderLimit-1; i++ {
		op := "no"
		if i <= 13 { // ceil(2 * 19 / 3)
			op = "yes"
		}
		must(t, vote(fmt.Sprintf("voter%d", i), op, 3))
	}
	must(t, vote("operator", "no", 3))
	must(t, vote("david", "accept", 3))
	nominee, err = s.lookup("elena")
	must(t, err)
	refused(t, vote("operator", "nominate", 3))
	nominee, err = s.lookup("operator")
	must(t, err)
	must(t, vote("david", "remove", 3))
	_, err = s.createFounder("overflow")
	refused(t, err)
	count, err := redis.Int(s.do("ZCARD", s.prefix+"site-founders"))
	must(t, err)
	if count != founderLimit {
		t.Fatal("incorrect final founder count")
	}
}

// Exercise the same forms for additions, removals and resignation. In
// particular, the subject must never have a veto via an old invitation.
func TestFounderTransitions(t *testing.T) {
	s, now, memberKey := moderatorFixture(t)
	key := founder(t, s, "second")
	other := founder(t, s, "third")
	second := authorRequest(t, s, "second", now)
	third := authorRequest(t, s, "third", now)
	actor := authorRequest(t, s, "operator", now)
	request := func(q *request, op string, subject *request, round int) error {
		q.w = httptest.NewRecorder()
		f := url.Values{"sub": {""}, "scope": {q.RoleScope("")}, "name": {subject.viewer()}, "serial": {num(subject.User.Serial)},
			"action": {op}, "round": {fmt.Sprint(round)}, "confirm": {q.viewer()}}
		f.Set("key", map[string]string{"second": key, "third": other, "david": memberKey}[q.viewer()])
		return q.post("/founders", f)
	}
	refused(t, request(second, "remove", second, 0))
	refused(t, request(second, "resign", third, 0))
	must(t, request(second, "remove", actor, 0))
	for _, op := range []string{"accept", "decline", "yes", "no", "cancel"} {
		_, err := s.run(changeElection, op, now, actor.viewer(), actor.User.keyHash, actor.viewer(),
			actor.User.Serial, 1, actor.founderMarker("", "1"))
		refused(t, err)
	}
	must(t, request(second, "yes", actor, 1))
	must(t, request(third, "no", actor, 1))
	u, err := s.lookup("operator")
	must(t, err)
	if !u.Mod {
		t.Fatal("one vote removed a founder")
	}

	// Key rotation cannot stop a removal. Demotion revokes every session
	// and alert destination, without touching unrelated account data.
	must(t, request(third, "remove", actor, 1))
	fresh := token()
	_, err = s.run(accounts, "rotate", now, "operator", actor.User.keyHash, digest(fresh))
	must(t, err)
	must(t, actor.login("operator", fresh))
	cookie := actor.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	page := getPage(t, actor.app, "/founders", 200, cookie).Body.String()
	if !strings.Contains(page, "Removal proposed") || strings.Contains(page, "Cast anonymous vote") ||
		strings.Contains(page, "Accept nomination") || !strings.Contains(page, "Step down") {
		t.Fatal("incorrect removal subject controls")
	}
	_, err = s.do("SET", s.prefix+"backup:chat:operator", "destination")
	must(t, err)
	_, err = s.do("HSET", s.prefix+"u:operator", "mod:music", 1)
	must(t, err)
	must(t, request(second, "yes", actor, 2))
	must(t, request(third, "yes", actor, 2))
	u, err = s.lookup("operator")
	must(t, err)
	if u.Mod || u.Founder || u.Balance != actor.User.Balance || u.CanModerate("") || !u.CanModerate("music") {
		t.Fatal("incorrect demotion")
	}
	n, err := redis.Int(s.do("EXISTS", s.prefix+"backup:chat:operator", s.prefix+"founder-election"))
	must(t, err)
	session, err := s.session(cookie.Value)
	must(t, err)
	if n != 0 || session != nil {
		t.Fatal("demotion left privileges or ballot state behind")
	}
	log := getPage(t, actor.app, "/modlog", 200, nil).Body.String()
	if !strings.Contains(log, "was removed as a founder of Home") || strings.Contains(log, "second") || strings.Contains(log, "third") {
		t.Fatal("public removal should identify only the subject")
	}

	// Neither of two founders can remove the other. Appointing a third
	// requires two explicit votes, even if the candidate already accepted.
	refused(t, request(second, "remove", third, 2))
	member := authorRequest(t, s, "david", now)
	must(t, request(third, "nominate", member, 2))
	must(t, request(member, "accept", member, 3))
	must(t, request(second, "yes", member, 3))
	u, err = s.lookup("david")
	must(t, err)
	if u.Mod {
		t.Fatal("the proposer must also cast a vote")
	}
	must(t, request(third, "yes", member, 3))
	u, err = s.lookup("david")
	must(t, err)
	if !u.Mod {
		t.Fatal("two unanimous founders failed to appoint")
	}

	// A resignation cancels a pending ballot instead of lowering its quorum.
	must(t, request(second, "remove", member, 3))
	must(t, request(second, "yes", member, 4))
	must(t, request(third, "resign", third, 4))
	refused(t, request(second, "yes", member, 4))
	refused(t, request(second, "remove", member, 5))
	must(t, request(member, "resign", member, 5))
	refused(t, request(second, "resign", second, 6))
	must(t, request(second, "nominate", member, 6))
	refused(t, request(second, "yes", member, 7))
	must(t, request(member, "accept", member, 7))
	u, err = s.lookup("david")
	must(t, err)
	if !u.Mod {
		t.Fatal("a sole founder's nomination should be enough on acceptance")
	}
}

func TestFounderResignationRace(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	founder(t, s, "second")
	done := make(chan error, 2)
	for _, name := range []string{"operator", "second"} {
		u, err := s.lookup(name)
		must(t, err)
		go func() {
			_, err := s.run(changeElection, "resign", now, name, u.keyHash, name, u.Serial, 0, "")
			done <- err
		}()
	}
	var resigned int
	for range 2 {
		if err := <-done; err == nil {
			resigned++
		} else {
			refused(t, err)
		}
	}
	count, err := redis.Int(s.do("ZCARD", s.prefix+"site-founders"))
	must(t, err)
	if count != 1 || resigned != 1 {
		t.Fatalf("%d founders left after %d resignations", count, resigned)
	}
}

func TestFounderRemovalDeadline(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	for _, name := range []string{"second", "third", "fourth"} {
		founder(t, s, name)
	}
	target, err := s.lookup("operator")
	must(t, err)
	act := func(who, op string, round int64) {
		t.Helper()
		q := authorRequest(t, s, who, now)
		state, err := s.run(changeElection, op, now, who, q.User.keyHash, target.Name,
			target.Serial, round, q.founderMarker("", num(round)))
		must(t, err)
		if state != "open" {
			t.Fatalf("premature decision: %s", state)
		}
	}
	// The subject is excluded, so two of three eligible votes suffice
	// at the deadline. One vote with two abstentions does not.
	for round, want := range []string{"closed", "removed"} {
		act("second", "remove", int64(round))
		act("second", "yes", int64(round+1))
		if round == 1 {
			act("third", "yes", 2)
		}
		now += 7 * 86400
		got, err := s.run(changeElection, "finish", now)
		must(t, err)
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
}
