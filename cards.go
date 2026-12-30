package main

import (
	"crypto/hmac"
	"encoding/base64"
	"encoding/json"
	"log"
	"net/url"
	"strings"

	"github.com/gomodule/redigo/redis"
)

var (
	cards             = script("cards", "authority", "modlog", "card_store")
	cardSummary       = script("card_summary", "authority", "restrictions", "card_store")
	cardScopesUpgrade = script("card_scopes_upgrade", "card_store")
)

// These numeric categories are the only reasons that reach the public log.
// Append new categories without reordering old ones.
var cardReasons = []string{"", "cards.spam", "cards.harassment", "cards.attacks", "cards.privacy",
	"cards.manipulation", "cards.cheating", "cards.disruption", "cards.other"}

const permanent int64 = 253402300800

func (l locale) cardReason(n int64) string {
	if n > 0 && n < int64(len(cardReasons)) {
		return l.text(cardReasons[n])
	}
	return l.text("cards.other")
}

func (l locale) cardLength(n int64) string {
	if n == 0 {
		return l.text("cards.permanent")
	}
	for _, unit := range []struct {
		seconds int64
		name    string
	}{{86400, "day"}, {3600, "hour"}, {60, "minute"}, {1, "second"}} {
		if n%unit.seconds == 0 {
			count := n / unit.seconds
			if count == 1 {
				return l.text("cards." + unit.name)
			}
			return l.text("cards."+unit.name+"s", count)
		}
	}
	return ""
}

// Private record. Only the member and moderators of the exact scope see it.
type cardRecord struct {
	ID, By, Time, Expires, Reason, Item, Root, Consumed, Revoked, Submitted, Reviewed, Cancelled int64
	Kind, Name, Sub, Note, Appeal, Outcome, Reply                                                string
}

func (c cardRecord) Permanent() bool { return c.Expires == permanent }

func (q *request) CardEnd(t int64) string {
	if t == permanent {
		return q.lang.text("cards.permanent")
	}
	return q.lang.dateTime(t)
}

func (l locale) cardLabel(kind string) string {
	switch kind {
	case "yellow":
		return l.text("cards.yellow")
	case "auto":
		return l.text("cards.automatic")
	default:
		return l.text("cards.red")
	}
}

func (c cardRecord) CanAppeal(now int64) bool {
	return c.Appeal == "" && c.Revoked == 0 && (now < c.Time+190*86400 || now < c.Expires)
}

type cardPage struct {
	Rows     []cardRecord
	Warnings int
	Ban      int64
	State    string
	More     bool
	InGame   bool
	Review   *cardDecision
	Signed   string
}

func (b *cardPage) Reasons() []string { return cardReasons }

type cardScope struct {
	Sub             string
	Warnings, Count int
	Ban             int64
}

func (s cardScope) Permanent() bool { return s.Ban == permanent }

type profileCards struct {
	Rows       []cardScope
	More       bool
	Prev, Next string
}

// Scope pagination is independent of the member's public posts.
func (p *page) profileCards(args url.Values) error {
	if !p.User.Reviewer() || p.User.Name == p.Profile.Name {
		return nil
	}
	const size = 8
	n := max(1, number(args.Get("scopes")))
	if n > 10000 {
		return missing()
	}
	start := (n - 1) * size
	params := []any{p.Now, p.viewer(), p.Profile.Name, start, size}
	if !p.User.HomeModerator() {
		grants := p.User.Moderates
		for i := start; i < int64(len(grants)) && i <= start+size; i++ {
			params = append(params, grants[i])
		}
	}
	raw, err := p.run(cardSummary, params...)
	if err != nil {
		return err
	}
	var summary profileCards
	if err := json.Unmarshal([]byte(raw), &summary); err != nil {
		return err
	}
	if len(summary.Rows) == 0 {
		return nil
	}
	link := func(page int64) string {
		values := p.r.URL.Query()
		values.Set("scopes", num(page))
		return p.Path + "?" + values.Encode() + "#moderation"
	}
	if n > 1 {
		summary.Prev = link(n - 1)
	}
	if summary.More {
		summary.Next = link(n + 1)
	}
	p.CardSummary = &summary
	return nil
}

func (p *page) cardPage(args url.Values, n int64) error {
	p.View = "cards"
	p.Cards = &cardPage{}
	name := strings.ToLower(strings.TrimSpace(args.Get("name")))
	if p.Path == "/account/cards" {
		p.Mode, p.Title, name = "mine", p.lang.text("cards.mine"), p.viewer()
	} else {
		if !p.User.Reviewer() {
			return missing()
		}
		p.Sub = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(args.Get("sub"))), "/")
		if !args.Has("sub") && !p.User.HomeModerator() {
			p.Sub = p.User.Moderates[0]
		}
		if !p.User.CanModerate(p.Sub) {
			return missing()
		}
		if err := p.checkCommunity(p.Sub); err != nil {
			return err
		}
		p.Mode, p.Title = "banned", p.lang.text("cards.banned")
		if args.Get("tab") == "appeals" {
			p.Mode, p.Title = "appeals", p.lang.text("cards.appeals")
		}
		if args.Get("tab") == "all" && p.User.HomeModerator() {
			p.Mode, p.Title = "allappeals", p.lang.text("cards.all_appeals")
		}
		if args.Has("item") {
			id, err := parseID(args.Get("item"))
			if err != nil {
				return err
			}
			it, err := p.get(id, "")
			if err != nil {
				return err
			}
			if it.Sub != p.Sub || it.Anonymous() || (it.Status != "live" && !it.HiddenComment()) {
				return missing()
			}
			p.Story, name = it, it.Author
		}
		if name != "" {
			var err error
			p.Profile, err = p.lookup(name)
			if err != nil {
				if _, ok := err.(*problem); ok {
					return bad("No member with that username.")
				}
				return err
			}
			p.Mode, p.Title = "member", p.lang.text("cards.moderate_member")
		}
	}
	raw, err := p.run(cards, p.Mode, p.Now, p.viewer(), p.Sub, name, (n-1)*feedSize, feedSize)
	if err != nil {
		return err
	}
	if err = json.Unmarshal([]byte(raw), p.Cards); err != nil {
		return err
	}
	p.pageLinks(p.Cards.More, n)
	return nil
}

// The signed preview binds the target, scope, evidence, current warnings
// and chosen action. A stale confirmation cannot silently escalate a ban.
type cardDecision struct {
	Op, Name, Sub, Kind, Note, State                             string
	ID, Item, Version, Reason, Duration, Submitted, Reviewed, At int64
	Escalates                                                    bool
}

func (l locale) cardSummary(d *cardDecision) string {
	switch d.Op {
	case "revoke":
		return l.text("cards.revoke_id", d.ID)
	case "uphold":
		return l.text("cards.uphold_id", d.ID)
	}
	if d.Escalates {
		return l.text("cards.escalation")
	}
	if d.Kind == "yellow" {
		return l.text("cards.warning_summary")
	}
	return l.text("cards.red") + " · " + l.cardLength(d.Duration)
}

func cardDuration(f url.Values) (int64, error) {
	switch f.Get("length") {
	case "permanent":
		return 0, nil
	case "3600", "86400", "604800", "2592000", "31536000":
		return number(f.Get("length")), nil
	case "custom":
		scale := map[string]int64{"minutes": 60, "hours": 3600, "days": 86400}[f.Get("unit")]
		n := number(f.Get("amount"))
		if scale > 0 && n > 0 && n < (permanent-1)/scale {
			return n * scale, nil
		}
	}
	return 0, bad("Choose a duration or enter a positive whole number for a custom ban.")
}

func (q *request) cardAction(path string, f url.Values) error {
	op := f.Get("op")
	if path == "/account/cards" && op == "ack" {
		if _, err := q.run(cards, "ack", q.Now, q.viewer(), "", q.viewer(), f.Get("notice")); err != nil {
			return err
		}
		return q.redirect(path)
	}
	if path == "/cards" && op == "confirm" {
		var d cardDecision
		encoded, mac, _ := strings.Cut(f.Get("decision"), ".")
		if !hmac.Equal([]byte(mac), []byte(q.sign("card", q.CSRF, encoded))) {
			return bad("Review this decision first.")
		}
		raw, err := base64.RawURLEncoding.DecodeString(encoded)
		if err != nil || json.Unmarshal(raw, &d) != nil || d.At > q.Now || d.At < q.Now-600 {
			return bad("Review this decision again.")
		}
		if _, err = q.run(cards, d.Op, q.Now, q.viewer(), d.Sub, d.Name, raw); err != nil {
			return err
		}
		if d.Op == "issue" && d.Sub == "" && (d.Kind == "red" || d.Escalates) {
			// Only the internal enforce operation can consume a marked seat.
			// Another player's next poll also settles it if this process stops.
			runner := &request{app: q.app, Now: q.Now, User: &account{Name: d.Name}}
			if _, err := runner.mineState("enforce", "", nil, 0); err != nil {
				log.Printf("pending Miniere forfeit (%T)", err)
			}
		}
		return q.redirect("/cards?sub=" + d.Sub + "&name=" + d.Name)
	}
	d := cardDecision{Op: op, Sub: f.Get("sub"), Name: f.Get("name"), At: q.Now, Note: strings.TrimSpace(f.Get("note"))}
	if d.Sub != "" && !validCommunity(d.Sub) {
		return missing()
	}
	if d.Note != "" && !validText(d.Note, 600) {
		return bad("Use up to 600 characters for the explanation.")
	}
	if path == "/account/cards" {
		if op != "appeal" || d.Note == "" {
			return bad("Explain what you would like us to review.")
		}
		d.ID = number(f.Get("id"))
		raw, err := json.Marshal(d)
		if err != nil {
			return err
		}
		if _, err = q.run(cards, "appeal", q.Now, q.viewer(), d.Sub, q.viewer(), raw); err != nil {
			return err
		}
		return q.redirect(path)
	}
	if !f.Has("sub") || !username.MatchString(d.Name) || !q.User.CanModerate(d.Sub) {
		return missing()
	}
	p := &page{request: q, Path: path, Sub: d.Sub, View: "cards", Title: q.lang.text("cards.review_decision"), Cards: &cardPage{Review: &d}}
	if op == "issue" {
		if err := p.cardPage(f, 1); err != nil {
			return err
		}
		if p.Profile == nil || p.Profile.Name != d.Name || p.Cards.State != f.Get("state") || p.Cards.Ban > 0 {
			return bad("Moderation history changed. Reload before issuing a card.")
		}
		d.Kind, d.Reason, d.State = f.Get("kind"), number(f.Get("reason")), p.Cards.State
		if d.Reason < 1 || d.Reason >= int64(len(cardReasons)) || (d.Reason == int64(len(cardReasons)-1) || p.Story == nil) && d.Note == "" {
			return bad("Choose a reason. Add an explanation for Other or when there is no linked contribution.")
		}
		if p.Story != nil {
			d.Item, d.Version = p.Story.ID, p.Story.Version
		}
		switch d.Kind {
		case "yellow":
			d.Escalates = p.Cards.Warnings == 2
		case "red":
			var err error
			if d.Duration, err = cardDuration(f); err != nil {
				return err
			}
		default:
			return bad("Choose a yellow or red card.")
		}
		if d.Sub == "" && (d.Escalates || d.Kind == "red") {
			var err error
			p.Cards.InGame, err = redis.Bool(q.do("EXISTS", q.prefix+"miniere:1:seat:"+d.Name))
			if err != nil {
				return err
			}
		}
		p.Cards.Review = &d
		p.Title = q.lang.text("cards.review_decision")
	} else if op == "revoke" || op == "uphold" {
		if d.Note == "" {
			return bad("Explain your decision to the member.")
		}
		d.ID = number(f.Get("id"))
		if d.ID < 1 {
			return missing()
		}
		raw, err := redis.Bytes(q.do("GET", q.prefix+"card:"+num(d.ID)))
		if err == redis.ErrNil {
			return missing()
		}
		if err != nil {
			return err
		}
		var c cardRecord
		if err = json.Unmarshal(raw, &c); err != nil {
			return err
		}
		if c.Name != d.Name || c.Sub != d.Sub || c.Revoked != 0 || c.Name == q.viewer() {
			return missing()
		}
		d.Submitted, d.Reviewed, d.Reason = c.Submitted, c.Reviewed, c.Reason
		if c.Appeal != "" && c.Outcome == "" && q.User.Serial == c.By {
			return bad("Another moderator must review the appeal.")
		}
	} else {
		return missing()
	}
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	encoded := base64.RawURLEncoding.EncodeToString(raw)
	p.Cards.Signed = encoded + "." + q.sign("card", q.CSRF, encoded)
	return q.render(200, p)
}
