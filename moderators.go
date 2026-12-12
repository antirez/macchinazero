package main

import (
	"net/url"
	"slices"
	"strings"

	"github.com/gomodule/redigo/redis"
)

var (
	changeRole    = script("moderators", "authority", "ballots", "modlog")
	reviewUpgrade = script("review_upgrade")
)

// The empty community is Home. "mod:" is its local grant, distinct from
// the original "mod" flag reserved for a site founder.
func moderatedCommunities(fields map[string]string) []string {
	var subs []string
	for field := range fields {
		if sub, ok := strings.CutPrefix(field, "mod:"); ok {
			subs = append(subs, sub)
		}
	}
	slices.Sort(subs)
	return subs
}

func (u *account) Reviewer() bool {
	return u != nil && (u.Mod || len(u.Moderates) > 0)
}

func (u *account) CanModerate(sub string) bool {
	return u != nil && (u.Mod || slices.Contains(u.Moderates, sub))
}

type nomination struct {
	Name, Proposer, Voter string
	Expires               int64
}

type moderatorList struct {
	Names                []string
	Pending              []nomination
	Version              int64
	CanVote, CanNominate bool
}

func (p *page) CanManageModerators() bool {
	return p.User != nil && (p.User.CanModerate(p.Sub) || slices.Contains(p.Founders, p.viewer()))
}

func (p *page) moderatorPage(args url.Values) error {
	p.View, p.Title = "moderators", "Moderators"
	p.Sub = args.Get("sub")
	if p.Sub != "" {
		if err := p.community(p.Sub); err != nil {
			return err
		}
		if p.Proposal != nil {
			return missing()
		}
		p.Title = "Moderators of #" + p.Sub
	} else {
		p.Title = "Home moderators"
	}
	b := &moderatorList{CanVote: slices.Contains(p.Founders, p.viewer())}
	b.CanNominate = b.CanVote || (p.Sub != "" && p.User.CanModerate(p.Sub)) || p.User.Mod
	p.Board = b
	if p.User.Mod {
		var err error
		p.Subs, err = redis.Strings(p.do("ZREVRANGE", p.prefix+"subs", 0, 499))
		if err != nil {
			return err
		}
		slices.Sort(p.Subs)
	}
	var err error
	b.Version, err = redis.Int64(p.do("HGET", p.prefix+"mod-versions", p.Sub))
	if err != nil && err != redis.ErrNil {
		return err
	}
	b.Names, err = redis.Strings(p.do("ZRANGE", p.prefix+"mods:"+p.Sub, 0, -1))
	if err != nil {
		return err
	}
	if !b.CanNominate {
		return nil
	}

	if b.Pending, err = p.nominations(); err != nil {
		return err
	}
	if args.Has("name") {
		name := strings.ToLower(strings.TrimSpace(args.Get("name")))
		if !username.MatchString(name) {
			return bad("Enter an existing username.")
		}
		p.Profile, err = p.lookup(name)
		if err != nil {
			return err
		}
		if p.Profile.Mod || name == p.viewer() {
			return bad("Choose another member.")
		}
		if args.Get("remove") == "1" {
			if !p.User.Mod || !slices.Contains(b.Names, name) {
				return missing()
			}
			p.Mode = "remove"
		} else {
			if slices.Contains(b.Names, name) {
				return bad("This member already moderates here.")
			}
			p.Mode = "nominate"
		}
	}
	return nil
}

// Only the community's founders and moderators can see nominations.
// Keep the roster separate so it can also be shown to other members.
func (p *page) nominations() ([]nomination, error) {
	if !p.CanManageModerators() || p.Sub == "" {
		return nil, nil
	}
	var pending []nomination
	rows, err := redis.StringMap(p.do("HGETALL", p.prefix+"ballots:"+p.Sub))
	if err != nil {
		return nil, err
	}
	for name, row := range rows {
		proposer, rest, _ := strings.Cut(row, ":")
		voter, expiry, _ := strings.Cut(rest, ":")
		if end := number(expiry); end > p.Now {
			pending = append(pending, nomination{name, proposer, voter, end})
		}
	}
	slices.SortFunc(pending, func(a, b nomination) int { return strings.Compare(a.Name, b.Name) })
	return pending, nil
}

func (q *request) changeModerator(f url.Values) error {
	sub, name := f.Get("sub"), f.Get("name")
	if !f.Has("sub") || (sub != "" && !validCommunity(sub)) || !username.MatchString(name) {
		return bad("Invalid community or member.")
	}
	_, err := q.run(changeRole, f.Get("action"), q.Now, q.viewer(), sub, name, f.Get("version"))
	if err != nil {
		return err
	}
	return q.redirect("/moderators?sub=" + sub)
}
