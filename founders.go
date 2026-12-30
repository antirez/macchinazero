package main

import (
	"crypto/hmac"
	"net/url"
	"slices"
	"strings"

	"github.com/gomodule/redigo/redis"
)

const founderLimit = 20

var (
	founderUpgrade = script("founder_upgrade", "founding_team")
	readElection   = script("founder_page", "authority", "revoke", "role_avatars")
	changeElection = script("founder_vote", "authority", "revoke", "modlog")
)

type founderElection struct {
	Members                   []string
	Avatars                   map[string]string
	Round, Serial, Expires    int64
	Candidate                 string
	Removal, CanVote          bool
	Accepted, Proposed, Voted bool
}

func (e *founderElection) Eligible() int {
	if e.Removal {
		return len(e.Members) - 1
	}
	return len(e.Members)
}

func (e *founderElection) Required() int { return (2*e.Eligible() + 2) / 3 }
func (e *founderElection) Full() bool    { return len(e.Members) >= founderLimit }

// A missing or altered community in a POST must never silently select Home.
func (q *request) RoleScope(sub string) string {
	return q.sign("role-scope", q.CSRF, sub)
}

func (q *request) validRoleScope(f url.Values) bool {
	sub := f.Get("sub")
	return len(f["sub"]) == 1 && (sub == "" || validCommunity(sub)) &&
		hmac.Equal([]byte(f.Get("scope")), []byte(q.RoleScope(sub)))
}

func (p *page) roleScope(args url.Values) error {
	if len(args["sub"]) > 1 {
		return missing()
	}
	return p.communityHeader(args.Get("sub"))
}

// Keep validation failures in the selected community. Authorization and
// scope failures must still use the ordinary not-found page.
func (p *page) roleError(err error) error {
	refusal, ok := err.(*problem)
	if !ok || (refusal.code != 400 && refusal.code != 404) {
		return err
	}
	canVote := p.Board != nil && p.Board.CanVote || p.Election != nil && p.Election.CanVote
	if !canVote {
		return err
	}
	p.Mode, p.Message = "role-error", p.lang.problem(refusal.message)
	if refusal.code == 404 {
		p.Message = p.lang.text("notice.that_member_isn_t_available_for_this")
	}
	if err := p.navigation(); err != nil {
		return err
	}
	return p.render(refusal.code, p)
}

// Preserve the original Home markers for an election open at upgrade.
func (q *request) founderMarker(sub, round string) string {
	if sub != "" {
		round = sub + ":" + round
	}
	return "v:" + q.sign("founder-vote", num(q.User.Serial), round)
}

func electionKey(base, sub string) string {
	if sub == "" {
		return base
	}
	return base + ":" + sub
}

func (p *page) founderPage(args url.Values) error {
	if err := p.roleScope(args); err != nil {
		return err
	}
	scope := communityLabel(p.Sub)
	c := p.primary.Get()
	rows, err := redis.Values(readElection.Do(c, p.prefix, p.viewer(), p.Now, p.Sub))
	c.Close()
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return missing()
	}
	e := &founderElection{}
	var avatars []any
	if _, err := redis.Scan(rows, &e.Members, &e.Round, &e.Candidate, &e.Serial,
		&e.Expires, &e.Accepted, &e.Proposed, &e.Removal, &avatars); err != nil {
		return err
	}
	if e.Avatars, err = redis.StringMap(avatars, nil); err != nil {
		return err
	}
	p.View, p.Title, p.Election = "founders", p.lang.text("title.founders_of", scope), e
	e.CanVote = slices.Contains(e.Members, p.viewer())
	if !e.CanVote {
		p.Title = p.lang.text("title.your_founder_nomination_for", scope)
		return nil
	}
	if args.Has("resign") {
		if len(e.Members) < 2 {
			return bad("Appoint another founder before stepping down.")
		}
		p.Mode, p.Title = "resign", p.lang.text("title.step_down_as_a_founder_of", scope)
		return nil
	}
	if e.Candidate != "" {
		if e.Removal {
			p.Title = p.lang.text("title.founder_removal_vote_in", scope)
			if e.Candidate == p.viewer() {
				return nil
			}
		}
		e.Voted, err = redis.Bool(p.do("HEXISTS", electionKey(p.prefix+"founder-election", p.Sub), p.founderMarker(p.Sub, num(e.Round))))
		return err
	}
	if !args.Has("name") {
		if name := args.Get("elected"); slices.Contains(e.Members, name) {
			p.Message = p.lang.text("notice.s_is_now_a_founder_of_s", name, scope)
		} else if args.Has("removed") {
			p.Message = p.lang.text("notice.the_founder_was_removed")
		} else if args.Has("closed") {
			p.Message = p.lang.text("notice.vote_closed_the_founder_list_is_unchanged")
		}
		return nil
	}
	name := strings.ToLower(strings.TrimSpace(args.Get("name")))
	if !username.MatchString(name) || name == p.viewer() {
		return bad("Choose another member.")
	}
	e.Removal = args.Has("remove")
	if e.Removal {
		if len(e.Members) < 3 || !slices.Contains(e.Members, name) {
			return bad("Removal requires at least three current founders.")
		}
		p.Title = p.lang.text("title.propose_removing_a_founder_of", scope)
	} else if e.Full() {
		return bad("The founder list is full.")
	}
	p.Profile, err = p.lookup(name)
	if err != nil {
		return err
	}
	if slices.Contains(e.Members, name) != e.Removal || p.Profile.Serial == 0 {
		return bad("Check the member’s current role and try again.")
	}
	e.Candidate, e.Serial = name, p.Profile.Serial
	return nil
}

func (q *request) founderAction(f url.Values) error {
	op, name, round := f.Get("action"), f.Get("name"), f.Get("round")
	sub := f.Get("sub")
	if !q.validRoleScope(f) || !username.MatchString(name) || number(f.Get("serial")) <= 0 || !f.Has("round") {
		return bad("Invalid founder action.")
	}
	if !q.User.accepts(strings.TrimSpace(f.Get("key"))) {
		return bad("Incorrect access key.")
	}
	if op == "resign" && strings.TrimSpace(f.Get("confirm")) != q.viewer() {
		return bad("Type your username to confirm that you want to step down.")
	}
	// The nomination opens the next round. In a one-person electorate it
	// also records the founder's approval under that round's marker.
	markerRound := round
	if op == "nominate" {
		markerRound = num(number(round) + 1)
	}
	result, err := q.run(changeElection, op, q.Now, q.viewer(), q.User.keyHash, name,
		f.Get("serial"), round, q.founderMarker(sub, markerRound), sub)
	if err != nil {
		return err
	}
	if sub == "" && (result == "resigned" || (result == "elected" && op == "accept")) {
		// All former sessions were revoked. This POST proved possession
		// of the access key, so issue a fresh session on this device only.
		if err := q.startSession(q.User); err != nil {
			return err
		}
	}
	path, sep := "/founders", "?"
	if sub != "" {
		path, sep = path+"?sub="+sub, "&"
		if result == "resigned" || result == "closed" && (op == "accept" || op == "decline") {
			return q.redirect("/s/" + sub)
		}
	}
	switch result {
	case "elected":
		return q.redirect(path + sep + "elected=" + name)
	case "removed":
		return q.redirect(path + sep + "removed=1")
	case "resigned":
		return q.redirect("/account?saved=resigned")
	case "closed":
		if op == "decline" || op == "accept" {
			return q.redirect("/account?saved=nomination-closed")
		}
		return q.redirect(path + sep + "closed=1")
	}
	return q.redirect(path)
}
