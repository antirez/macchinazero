package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

func cardList(t *testing.T, q *request, op, sub, name string, offset int) cardPage {
	t.Helper()
	raw, err := q.run(cards, op, q.Now, q.viewer(), sub, name, offset, 25)
	must(t, err)
	var list cardPage
	must(t, json.Unmarshal([]byte(raw), &list))
	return list
}
func offerCard(t *testing.T, q *request, sub, name, kind, length string, id int64) url.Values {
	t.Helper()
	list := cardList(t, q, "member", sub, name, 0)
	f := url.Values{"op": {"issue"}, "kind": {kind}, "length": {length}, "name": {name}, "sub": {sub}, "state": {list.State}, "note": {"Private detail <payload>"}, "reason": {"2"}}
	if id != 0 {
		f.Set("item", num(id))
	}
	if length == "custom" {
		f.Set("amount", "17")
		f.Set("unit", "minutes")
	}
	return reviewCard(t, q, f)
}
func reviewCard(t *testing.T, q *request, f url.Values) url.Values {
	t.Helper()
	w := httptest.NewRecorder()
	q.w = w
	must(t, q.post("/cards", f))
	offer := regexp.MustCompile("name=\"decision\" value=\"([^\"]+)\"").FindStringSubmatch(w.Body.String())
	if len(offer) != 2 || !strings.Contains(w.Body.String(), q.lang.text("cards.confirm")) {
		t.Fatalf("missing confirmation: status %d", w.Code)
	}
	return url.Values{"op": {"confirm"}, "decision": {offer[1]}}
}
func postCard(t *testing.T, q *request, f url.Values) {
	t.Helper()
	q.w = httptest.NewRecorder()
	must(t, q.post("/cards", f))
	if q.w.(*httptest.ResponseRecorder).Code != 303 {
		t.Fatal("missing card redirect")
	}
}

func TestCardLifecycle(t *testing.T) {
	s, now, key := moderatorFixture(t)
	a := authorRequest(t, s, "alice", now)
	a.CSRF = token()
	b := authorRequest(t, s, "bruno", now)
	b.CSRF = token()
	d := authorRequest(t, s, "david", now)
	must(t, d.login("david", key))
	session := d.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	must(t, a.login("alice", key))
	mod := a.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	getPage(t, d.app, "/cards", 404, session)
	getPage(t, d.app, "/cards?sub=", 404, mod)
	getPage(t, d.app, "/cards?sub=music&name=david", 200, mod)
	offer := offerCard(t, a, "music", "david", "yellow", "", 0)
	if len(cardList(t, a, "member", "music", "david", 0).Rows) != 0 {
		t.Fatal("preview issued card")
	}
	refused(t, b.post("/cards", offer))
	postCard(t, a, offer)
	refused(t, a.post("/cards", offer))
	if !strings.Contains(getPage(t, d.app, "/", 200, session).Body.String(), "You have a moderation notice") {
		t.Fatal("notice missing")
	}
	third := offerCard(t, a, "music", "david", "yellow", "", 0)
	postCard(t, a, third)
	refused(t, a.post("/cards", third))
	next := offerCard(t, a, "music", "david", "yellow", "", 0)
	if !strings.Contains(a.w.(*httptest.ResponseRecorder).Body.String(), "automatic 7-day ban") {
		t.Fatal("escalation was not disclosed")
	}
	postCard(t, a, next)
	status := cardList(t, a, "member", "music", "david", 0)
	if status.Warnings != 0 || status.Ban != now+7*86400 || len(status.Rows) != 3 || status.Rows[0].Kind != "auto" {
		t.Fatalf("bad escalation %+v", status)
	}
	if cardList(t, a, "member", "home", "david", 0).Ban != 0 {
		t.Fatal("scope leaked")
	}
	public := getPage(t, a.app, "/modlog?sub=music", 200, nil).Body.String()
	if strings.Contains(public, "david") || strings.Contains(public, "Private detail") || !strings.Contains(public, "automatic 7-day ban") || !strings.Contains(public, "Harassment") {
		t.Fatal("incorrect public log")
	}
	bans := getPage(t, a.app, "/cards?sub=music", 200, mod).Body.String()
	if !strings.Contains(bans, "Review or lift ban") || !strings.Contains(bans, "david") {
		t.Fatal("no active ban")
	}
	mine := getPage(t, d.app, "/account/cards", 200, session).Body.String()
	if !strings.Contains(mine, "Private detail &lt;payload&gt;") || !strings.Contains(mine, "Submit appeal") {
		t.Fatal("private evidence or appeal missing")
	}
	appeal := url.Values{"op": {"appeal"}, "sub": {"music"}, "id": {"1"}, "note": {"Wrong person"}}
	must(t, d.post("/account/cards", appeal))
	refused(t, d.post("/account/cards", appeal))
	if !strings.Contains(getPage(t, a.app, "/cards?sub=music&tab=appeals", 200, mod).Body.String(), "Another moderator must review") {
		t.Fatal("issuer reviewed appeal")
	}
	resolve := url.Values{"op": {"revoke"}, "name": {"david"}, "id": {"1"}, "sub": {"music"}, "note": {"Corrected"}}
	refused(t, a.post("/cards", resolve))
	postCard(t, b, reviewCard(t, b, resolve))
	status = cardList(t, a, "member", "music", "david", 0)
	if status.Warnings != 2 || status.Ban != 0 || status.Rows[2].Outcome != "reversed" || len(cardList(t, a, "appeals", "music", "", 0).Rows) != 0 {
		t.Fatalf("bad reversal %+v", status)
	}
	postCard(t, a, offerCard(t, a, "music", "david", "yellow", "", 0))
	a.Now += 7 * 86400
	if cardList(t, a, "member", "music", "david", 0).Ban != 0 {
		t.Fatal("expiry needs worker")
	}
	_, err := s.run(cards, "clean", a.Now)
	must(t, err)
	if len(cardList(t, a, "banned", "music", "", 0).Rows) != 0 {
		t.Fatal("expired ban listed")
	}
	a.Now += 300 * 86400
	_, err = s.run(cards, "clean", a.Now)
	must(t, err)
	if len(cardList(t, a, "member", "music", "david", 0).Rows) != 0 {
		t.Fatal("expired records retained")
	}
}

func TestCardEnforcement(t *testing.T) {
	s, now, key := moderatorFixture(t)
	a := authorRequest(t, s, "alice", now)
	must(t, a.login("alice", key))
	mod := a.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	root := &item{Sub: "music", content: content{Title: "Music"}}
	_, err := s.insert(root, "operator", "", "", now)
	must(t, err)
	replies := func(author string) *item {
		return &item{Root: root.ID, Parent: root.ID, Author: author, content: content{Text: "test"}}
	}
	comment := replies("")
	_, err = s.insert(comment, "david", "", "", now)
	must(t, err)
	for _, it := range []*item{root, comment} {
		page := getPage(t, a.app, "/review?id="+num(it.ID), 200, mod).Body.String()
		if !strings.Contains(page, "Moderate user") {
			t.Fatal("missing user moderation link")
		}
		getPage(t, a.app, "/cards?sub=music&item="+num(it.ID), 200, mod)
		getPage(t, a.app, "/cards?sub=home&item="+num(it.ID), 404, mod)
	}
	postCard(t, a, offerCard(t, a, "music", "david", "yellow", "", comment.ID))
	refused(t, a.post("/cards", offerCard(t, a, "music", "david", "yellow", "", comment.ID)))
	postCard(t, a, offerCard(t, a, "music", "david", "red", "custom", 0))
	if cardList(t, a, "member", "music", "david", 0).Ban != now+1020 {
		t.Fatal("custom length")
	}
	blocked := func(err error) {
		t.Helper()
		refused(t, err)
		if !strings.Contains(err.Error(), "suspended") {
			t.Fatalf("unrelated refusal %v", err)
		}
	}
	for _, alias := range []string{"", "ghost-1234567890"} {
		_, err = s.insert(replies(alias), "david", "", "", now+120)
		blocked(err)
		_, err = s.insert(&item{Sub: "music", Author: alias, content: content{Title: "blocked"}}, "david", "", "", now+120)
		blocked(err)
	}
	for _, op := range []string{"up", "down"} {
		_, err = s.run(votes, op, now, "david", root.ID, 1)
		blocked(err)
	}
	_, err = s.run(votes, "love", now, "david", comment.ID)
	blocked(err)
	_, err = s.run(moderate, "edit", now, "david", comment.ID)
	blocked(err)
	_, err = s.insert(&item{Sub: "home", content: content{Title: "Allowed"}}, "david", "", "", now+120)
	must(t, err)
	_, err = s.do("DEL", s.prefix+"cool:comment:david")
	must(t, err)
	_, err = s.insert(replies(""), "david", "", "", now+1020)
	must(t, err)
	_, err = s.adminDecision("nominate", now, "operator", "", "elena", 0)
	must(t, err)
	op := authorRequest(t, s, "elena", now)
	must(t, op.login("elena", key))
	admin := op.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	postCard(t, op, offerCard(t, op, "", "david", "red", "permanent", 0))
	if !strings.Contains(getPage(t, op.app, "/cards", 200, admin).Body.String(), "david") {
		t.Fatal("active permanent ban missing")
	}
	member := authorRequest(t, s, "david", now)
	must(t, member.login("david", key))
	session := member.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	thread := getPage(t, member.app, root.Permalink(), 200, session).Body.String()
	if !strings.Contains(thread, "Music") || !strings.Contains(thread, "You have a moderation notice") {
		t.Fatal("a permanent Home ban must still allow signed-in reading")
	}
	notices := getPage(t, member.app, "/account/cards", 200, session).Body.String()
	if !strings.Contains(notices, "Permanent") || !strings.Contains(notices, "Submit appeal") {
		t.Fatal("permanently banned member cannot see the decision or appeal")
	}
	_, err = s.insert(replies(""), "david", "", "", now+6000)
	blocked(err)
	_, err = s.insert(&item{Sub: "home", content: content{Title: "blocked"}}, "david", "", "", now+6000)
	blocked(err)
	_, err = s.run(communities, "propose", now, "david", "test", 9)
	refused(t, err)
	_, err = s.run(accounts, "reading", now, "david")
	blocked(err)
	_, err = s.run(moderate, "anonymize", now+7*86400, "david", comment.ID, 1, comment.Version, "ghost-234abc", "fingerprint")
	must(t, err)
	if c := cardList(t, a, "member", "music", "david", 0).Rows[1]; c.Item != 0 || c.Root != 0 {
		t.Fatal("retained link after byline removal")
	}
	_, err = s.run(moderate, "report", now, "david", root.ID, 1, false, "privacy")
	must(t, err)
	d, err := s.lookup("david")
	must(t, err)
	must(t, s.retireAccount(d, now, ""))
	drainDeletion(t, s, now)
	if strings.Contains(getPage(t, op.app, "/cards", 200, admin).Body.String(), "david") {
		t.Fatal("deleted account still listed as banned")
	}
	for _, name := range []string{"david", "neverregistered"} {
		result := getPage(t, op.app, "/cards?name="+name, 400, admin).Body.String()
		if !strings.Contains(result, "No member with that username.") || strings.Contains(result, "Private detail") {
			t.Fatal("moderation search exposed a retired account or its cases")
		}
	}
	for _, key := range []string{"cards:david", "card-scopes:david", "cases:music:david", "cases::david", "yellow:music:david", "card:1", "card:2", "card:3", "banned:", "banned:music", "card-due", "card-purge"} {
		n, err := redis.Int(s.do("EXISTS", s.prefix+key))
		must(t, err)
		if n != 0 {
			t.Fatal("retained " + key)
		}
	}
}

func TestCardPagination(t *testing.T) {
	s, now, key := moderatorFixture(t)
	_, err := s.do("HSET", s.prefix+"u:elena", "mod:", "admin")
	must(t, err)
	op := authorRequest(t, s, "elena", now)
	must(t, op.login("elena", key))
	session := op.w.(*httptest.ResponseRecorder).Result().Cookies()[0]
	for i := range 28 {
		name := fmt.Sprintf("reader%02d", i)
		_, err := s.run(accounts, "register", now, name, digest(token()), token(), name, name, 192)
		must(t, err)
		duration := int64(3600)
		if i == 26 {
			duration = 60
		}
		raw, err := json.Marshal(cardDecision{Kind: "red", Reason: 3, State: "0:0:", Duration: duration})
		must(t, err)
		_, err = s.run(cards, "issue", now, "operator", "", name, raw)
		must(t, err)
	}
	list := cardList(t, op, "banned", "", "", 0)
	if !list.More || list.Rows[0].Name != "reader27" || list.Rows[24].Name != "reader03" {
		t.Fatalf("order %+v", list)
	}
	list = cardList(t, op, "banned", "", "", 25)
	if list.More || len(list.Rows) != 3 || list.Rows[2].Name != "reader00" {
		t.Fatal("incorrect second page")
	}
	first := getPage(t, op.app, "/cards", 200, session).Body.String()
	second := getPage(t, op.app, "/cards?page=2", 200, session).Body.String()
	if !strings.Contains(first, "/cards?page=2") || strings.Contains(first, "reader02") || !strings.Contains(second, "reader02") || strings.Contains(second, "reader03") {
		t.Fatal("broken ban page navigation")
	}
	op.Now += 60
	list = cardList(t, op, "banned", "", "", 0)
	if len(list.Rows) != 25 || list.Rows[1].Name != "reader25" || list.Rows[24].Name != "reader02" {
		t.Fatal("expired ban left a hole on page one")
	}
}

func TestCardRace(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	q := authorRequest(t, s, "alice", now)
	f := offerCard(t, q, "music", "david", "yellow", "", 0)
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() { other := *q; other.w = httptest.NewRecorder(); _ = other.post("/cards", f) })
	}
	wg.Wait()
	if cardList(t, q, "member", "music", "david", 0).Warnings != 1 {
		t.Fatal("duplicate warnings")
	}
	q.Now += 90 * 86400
	if cardList(t, q, "member", "music", "david", 0).Warnings != 0 {
		t.Fatal("expired warning")
	}
	offer := offerCard(t, q, "music", "david", "red", "604800", 0)
	_, err := s.do("HDEL", s.prefix+"u:alice", "mod:music")
	must(t, err)
	refused(t, q.post("/cards", offer))
}

func TestCardMiniere(t *testing.T) {
	for _, n := range []int{2, 4, 8} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			ps := mineAccounts(t, n)
			s := ps[0].store
			founder(t, s, "operator")
			admin := authorRequest(t, s, "operator", time.Now().Unix())
			for _, q := range ps {
				_, err := s.do("HDEL", s.prefix+"u:"+q.viewer(), "founder", "mod")
				must(t, err)
			}
			var v mineView
			if n == 2 {
				id := mineAction(t, ps[0], "join", "").ID
				mineAction(t, ps[1], "join", "")
				mineAction(t, ps[1], "ready", id)
				v = mineAction(t, ps[0], "ready", id)
			} else {
				v, ps = startMineTeam(t, ps)
			}
			target := ps[v.Actor]
			postCard(t, admin, offerCard(t, admin, "", target.viewer(), "red", "86400", 0))
			opponent := ps[(v.Actor+1)%n]
			other := mineAction(t, opponent, "poll", v.ID)
			if n == 2 {
				if other.Board.Reason != "Forfeit" || other.Board.Winner != 1-v.Actor {
					t.Fatal("duel not settled")
				}
				balance(t, s, opponent.viewer(), 4099)
				onlyMineMatch(t, opponent)
			} else if other.Out&(1<<v.Actor) == 0 || other.Actor == v.Actor || other.Board.Reason != "" {
				t.Fatalf("wrong team state %d %d", other.Out, other.Actor)
			}
			for _, op := range []string{"join", "practice", "live", "poll"} {
				_, err := target.mineState(op, v.ID, nil, 0)
				refused(t, err)
			}
		})
	}
}

func TestCardMiniereQueues(t *testing.T) {
	ps := mineAccounts(t, 4)
	s := ps[0].store
	founder(t, s, "operator")
	admin := authorRequest(t, s, "operator", ps[0].Now)
	for _, q := range ps[:2] {
		_, err := s.do("HDEL", s.prefix+"u:"+q.viewer(), "founder", "mod")
		must(t, err)
	}
	joinSize(t, ps[0], 2)
	postCard(t, admin, offerCard(t, admin, "", ps[0].viewer(), "red", "3600", 0))
	v := joinSize(t, ps[1], 2)
	if v.Paired {
		t.Fatal("banned seat paired in duel")
	}
	mineAction(t, ps[1], "cancel", v.ID)
	team := joinSize(t, ps[1], 4)
	joinSize(t, ps[2], 4)
	postCard(t, admin, offerCard(t, admin, "", ps[1].viewer(), "red", "3600", 0))
	v = mineAction(t, ps[2], "poll", team.ID)
	if len(v.Players) != 1 || v.Players[0] != ps[2].viewer() {
		t.Fatalf("queue changed: %v", v.Players)
	}
	for _, q := range ps {
		balance(t, s, q.viewer(), 4096)
	}
}

func TestCardMiniereInterruptedForfeit(t *testing.T) {
	a, b := minePlayers(t)
	s := a.store
	founder(t, s, "operator")
	_, err := s.do("HDEL", s.prefix+"u:"+a.viewer(), "founder", "mod")
	must(t, err)
	id := joinSize(t, a, 2).ID
	joinSize(t, b, 2)
	mineAction(t, b, "ready", id)
	mineAction(t, a, "ready", id)
	before, err := b.mineState("poll", id, nil, 0)
	must(t, err)
	// Interrupt the server between the decision and the normal forfeit.
	raw, err := json.Marshal(cardDecision{Kind: "red", Reason: 6, State: "0:0:", Duration: 3600})
	must(t, err)
	_, err = s.run(cards, "issue", a.Now, "operator", "", a.viewer(), raw)
	must(t, err)
	c := s.primary.Get()
	row, err := redis.Strings(mineMessages.Do(c, s.prefix, a.viewer(), id, a.Now, 0, "hello"))
	c.Close()
	must(t, err)
	if row[0] != "closed" {
		t.Fatal("chat still active")
	}
	stale, err := b.mineState("save", id, before.mineRound, before.Rev)
	must(t, err)
	if stale.Status != "retry" {
		t.Fatal("stale save overwrote forfeit")
	}
	for range 2 {
		after, err := b.mineState("poll", id, nil, 0)
		must(t, err)
		if after.Board.Reason != "Forfeit" || after.Board.Winner != 1 {
			t.Fatal("missed interrupted forfeit")
		}
	}
	balance(t, s, b.viewer(), 4099)
	onlyMineMatch(t, b)
}

func TestCardStaffAndScope(t *testing.T) {
	s, now, _ := moderatorFixture(t)
	_, err := s.do("HSET", s.prefix+"u:elena", "mod:", "admin")
	must(t, err)
	local := authorRequest(t, s, "alice", now)
	home := authorRequest(t, s, "elena", now)
	owner := authorRequest(t, s, "operator", now)
	for _, pair := range []struct {
		q    *request
		name string
	}{{local, "bruno"}, {local, "elena"}, {home, "operator"}, {owner, "operator"}} {
		refused(t, pair.q.post("/cards", offerCard(t, pair.q, "music", pair.name, "red", "3600", 0)))
	}
	postCard(t, home, offerCard(t, home, "music", "alice", "red", "3600", 0))
	_, err = s.run(cards, "banned", now, "alice", "music", "", 0, 25)
	refused(t, err)
	u, err := s.lookup("alice")
	must(t, err)
	if u.CanModerate("music") || !u.CanModerate("home") {
		t.Fatal("incorrect scoped suspension")
	}
	if len(u.Creates) != 2 {
		t.Fatal("suspension removed creator attribution")
	}
	// Someone appointed after receiving a warning cannot review it themselves.
	postCard(t, owner, offerCard(t, owner, "music", "david", "yellow", "", 0))
	_, err = s.do("HSET", s.prefix+"u:david", "mod:music", "admin")
	must(t, err)
	d := authorRequest(t, s, "david", now)
	refused(t, d.post("/cards", url.Values{"op": {"revoke"}, "name": {"david"}, "id": {"2"}, "sub": {"music"}, "note": {"self"}}))
	postCard(t, owner, offerCard(t, owner, "", "elena", "red", "3600", 0))
	_, err = s.run(cards, "banned", now, "elena", "music", "", 0, 25)
	refused(t, err)
	u, err = s.lookup("elena")
	must(t, err)
	if u.Reviewer() {
		t.Fatal("suspended Home admin still has access")
	}
}
