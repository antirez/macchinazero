package main

import (
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/gomodule/redigo/redis"
)

var (
	changeRole    = script("moderators", "authority", "ballots", "modlog")
	readRoles     = script("moderator_list", "authority", "ballots", "role_avatars")
	reviewUpgrade = script("review_upgrade")
)

// The empty community is Home. "mod:" is its local grant, distinct from
// the original "mod" flag reserved for a Home founder.
func communityRoles(fields map[string]string) (moderates, founds, creates []string) {
	// A suspension withholds moderation grants without changing creator credit.
	now := time.Now().Unix()
	blocked := number(fields["blocked:"]) > now
	for field, value := range fields {
		// Original creator credit never grants moderation powers.
		if sub, ok := strings.CutPrefix(field, "creator:"); ok {
			creates = append(creates, sub)
		}
		if sub, ok := strings.CutPrefix(field, "mod:"); ok && !blocked && number(fields["blocked:"+sub]) <= now {
			moderates = append(moderates, sub)
			if value == "founder" && sub != "" {
				founds = append(founds, sub)
			}
		}
	}
	slices.Sort(moderates)
	slices.Sort(founds)
	slices.Sort(creates)
	return moderates, founds, creates
}

func (u *account) Reviewer() bool {
	return u != nil && (u.Mod || len(u.Moderates) > 0)
}

func (u *account) HomeModerator() bool {
	return u != nil && (u.Mod || slices.Contains(u.Moderates, ""))
}

// Profiles show site-wide powers separately from direct community roles.
func (u *account) LocalRoles() []string {
	roles := u.Moderates
	if len(roles) > 0 && roles[0] == "" { // communityRoles sorts Home first.
		return roles[1:]
	}
	return roles
}

func (u *account) CanModerate(sub string) bool {
	return u.HomeModerator() || u != nil && slices.Contains(u.Moderates, sub)
}

func (u *account) FounderOf(sub string) bool {
	if u == nil {
		return false
	}
	if sub == "" {
		return u.Mod
	}
	return slices.Contains(u.Founds, sub)
}

type nomination struct {
	Name                        string
	Expires                     int64
	Removal, Proposed, Approved bool
	Approvals                   int
}

type moderatorList struct {
	Names, Founders []string
	Avatars         map[string]string
	Pending         []nomination
	Version         int64
	CanVote         bool
}

func (b *moderatorList) Required() int { return len(b.Founders)/2 + 1 }

func (b *moderatorList) Proposed(name string) bool {
	return slices.ContainsFunc(b.Pending, func(n nomination) bool { return n.Name == name })
}

func (s *store) adminSeed(user, sub string) string {
	return s.sign("admin-approval", user, sub)
}

func (p *page) adminBoard(sub string) (*moderatorList, error) {
	c := p.primary.Get()
	rows, err := redis.Values(readRoles.Do(c, p.prefix, sub, p.viewer(), p.Now, p.adminSeed(p.viewer(), sub)))
	c.Close()
	if err != nil {
		return nil, err
	}
	b := &moderatorList{}
	var pending, avatars []any
	if _, err = redis.Scan(rows, &b.Version, &b.Names, &b.Founders, &pending, &avatars); err != nil {
		return nil, err
	}
	if b.Avatars, err = redis.StringMap(avatars, nil); err != nil {
		return nil, err
	}
	b.CanVote = slices.Contains(b.Founders, p.viewer())
	if err := redis.ScanSlice(pending, &b.Pending); err != nil {
		return nil, err
	}
	slices.SortFunc(b.Pending, func(a, b nomination) int { return strings.Compare(a.Name, b.Name) })
	return b, nil
}

func (p *page) moderatorPage(args url.Values) error {
	if err := p.roleScope(args); err != nil {
		return err
	}
	p.View, p.Title = "admins", p.lang.text("title.admins_of", communityLabel(p.Sub))
	b, err := p.adminBoard(p.Sub)
	if err != nil {
		return err
	}
	p.Board = b
	if !args.Has("name") {
		return nil
	}
	if !b.CanVote {
		return missing()
	}
	name := strings.ToLower(strings.TrimSpace(args.Get("name")))
	if !username.MatchString(name) || name == p.viewer() {
		return bad("Choose another member.")
	}
	p.Profile, err = p.lookup(name)
	if err != nil {
		return err
	}
	if (p.Profile.Mod && args.Get("remove") != "1") || slices.Contains(b.Founders, name) || b.Proposed(name) {
		return bad("Choose a member without founder privileges or an open proposal here.")
	}
	if args.Get("remove") == "1" {
		if !slices.Contains(b.Names, name) {
			return missing()
		}
		p.Mode = "remove"
	} else {
		if slices.Contains(b.Names, name) {
			return bad("This member is already an admin here.")
		}
		p.Mode = "nominate"
	}
	return nil
}

func (s *store) adminDecision(op string, now int64, user, sub, name string, version any) (string, error) {
	return s.run(changeRole, op, now, user, sub, name, version, s.adminSeed(user, sub))
}

func (q *request) changeModerator(f url.Values) error {
	sub, name := f.Get("sub"), f.Get("name")
	if !q.validRoleScope(f) || !username.MatchString(name) {
		return bad("Invalid community or member.")
	}
	if _, err := q.adminDecision(f.Get("action"), q.Now, q.viewer(), sub, name, f.Get("version")); err != nil {
		return err
	}
	return q.redirect("/admins?sub=" + sub)
}
