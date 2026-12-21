package main

import (
	"hash/fnv"
	"math/rand/v2"
	"slices"
	"sort"

	"github.com/gomodule/redigo/redis"
)

var readReminders = script("role_reminders", "authority", "ballots", "revoke")
var homeCommunityIDs = script("home_communities")

type roleNotice struct{ Label, URL string }

func (p *page) roleNotice(sub, path, label string) {
	link := "/" + path
	if sub != "" {
		link += "?sub=" + sub
	}
	p.RoleNotices = append(p.RoleNotices, roleNotice{p.lang.text(label, communityLabel(sub)), link})
}

type pendingRole struct {
	sub, candidate, round string
	admins                bool
}

func (p *page) navigation() error {
	var checks []pendingRole
	if p.User.Mod {
		checks = append(checks, pendingRole{})
	}
	for _, sub := range p.User.Founds {
		checks = append(checks, pendingRole{sub: sub})
	}
	if err := p.headerControls(checks); err != nil {
		return err
	}
	if p.View == "feed" && p.Path == "/" && p.Prev == "" && len(p.Followed) > 0 {
		if err := p.homeCommunities(); err != nil {
			return err
		}
	}
	return p.roleReminders(checks)
}

// A single pipeline suffices when there are no open ballots. Following
// reuses the same subscription snapshot it used to build the feed.
func (p *page) headerControls(checks []pendingRole) error {
	c := p.primary.Get()
	defer c.Close()
	fields := []any{&p.UnreadReplies}
	if err := c.Send("ZCARD", p.prefix+"alerts:"+p.viewer()); err != nil {
		return err
	}
	if err := c.Send("ZRANGEBYSCORE", p.prefix+"founder-invites:"+p.viewer(), "("+num(p.Now), "+inf", "LIMIT", 0, 21); err != nil {
		return err
	}
	fields = append(fields, &p.Invitations)
	for i, check := range checks {
		sub := check.sub
		if err := c.Send("HGET", electionKey(p.prefix+"founder-election", sub), "candidate"); err != nil {
			return err
		}
		if err := c.Send("GET", electionKey(p.prefix+"founder-round", sub)); err != nil {
			return err
		}
		if err := c.Send("EXISTS", p.prefix+"ballots:"+sub); err != nil {
			return err
		}
		fields = append(fields, &checks[i].candidate, &checks[i].round, &checks[i].admins)
	}
	if p.Followed == nil {
		if err := c.Send("SMEMBERS", p.prefix+"following:"+p.viewer()); err != nil {
			return err
		}
		fields = append(fields, &p.Followed)
	}
	// Show one appeals shortcut for each scope that needs attention.
	appealCounts := make([]int, len(p.User.Moderates))
	if p.User.HomeModerator() {
		if err := c.Send("ZCARD", p.prefix+"appeals"); err != nil {
			return err
		}
		fields = append(fields, &p.OpenAppeals)
	} else {
		for i, sub := range p.User.Moderates {
			if err := c.Send("ZCARD", p.prefix+"appeals:"+sub); err != nil {
				return err
			}
			fields = append(fields, &appealCounts[i])
		}
	}
	// The global queue already includes every community. Local moderators
	// only get counts from their own queues, including "check:" for Home.
	if p.User.HomeModerator() {
		if err := c.Send("ZCARD", p.prefix+"check"); err != nil {
			return err
		}
		fields = append(fields, &p.PendingReviews)
	} else {
		for _, sub := range p.User.Moderates {
			if err := c.Send("ZCARD", p.prefix+"check:"+sub); err != nil {
				return err
			}
		}
	}
	values, err := redis.Values(c.Do(""))
	if err != nil {
		return err
	}
	queues, err := redis.Scan(values, fields...)
	if err != nil {
		return err
	}
	for i, n := range appealCounts {
		if n > 0 {
			p.AppealScopes = append(p.AppealScopes, p.User.Moderates[i])
		}
	}
	sort.Strings(p.Followed)
	p.ReviewURL = "/review"
	for i, reply := range queues {
		n, err := redis.Int(reply, nil)
		if err != nil {
			return err
		}
		if n == 0 && p.View != "review" {
			continue
		}
		sub := p.User.Moderates[i]
		if p.ReviewCounts == nil {
			p.ReviewCounts = make(map[string]int)
		}
		if n > 0 && p.PendingReviews == 0 {
			p.ReviewURL = "/review?sub=" + sub
		}
		p.ReviewCounts[sub] = n
		p.PendingReviews += n
	}
	if p.View == "review" && p.User.HomeModerator() {
		return p.founderReviewCounts(c)
	}
	return nil
}

// A single extra round trip handles all open votes, including concurrent
// nominations of the same member by unrelated communities.
func (p *page) roleReminders(checks []pendingRole) error {
	args := []any{p.prefix, p.viewer(), p.Now}
	for _, sub := range p.Invitations {
		if p.View != "founders" || p.Sub != sub {
			args = append(args, "invite", sub, "")
		}
	}
	for _, check := range checks {
		sub := check.sub
		if check.candidate != "" && (p.View != "founders" || p.Sub != sub) {
			args = append(args, check.round, sub, p.founderMarker(sub, check.round))
		}
		if check.admins && (p.View != "admins" || p.Sub != sub) {
			args = append(args, "admin", sub, p.adminSeed(p.viewer(), sub))
		}
	}
	if len(args) == 3 {
		return nil
	}
	c := p.primary.Get()
	rows, err := redis.Values(readReminders.Do(c, args...))
	c.Close()
	if err != nil {
		return err
	}
	for _, raw := range rows {
		row, err := redis.Strings(raw, nil)
		if err != nil {
			return err
		}
		switch row[1] {
		case "invite":
			p.roleNotice(row[0], "founders", "notice.you_ve_been_nominated_as_a_founder")
		case "vote":
			p.roleNotice(row[0], "founders", "notice.founder_vote_in")
		case "subject":
			p.roleNotice(row[0], "founders", "notice.vote_on_your_founder_role_in")
		case "admin":
			p.roleNotice(row[0], "admins", "notice.admin_vote_in")
		}
	}
	return nil
}

func (p *page) subscriptions() error {
	names, err := redis.Strings(p.do("SMEMBERS", p.prefix+"following:"+p.viewer()))
	if err != nil {
		return err
	}
	sort.Strings(names)
	p.Followed = names
	return nil
}

func (p *page) Follows(name string) bool {
	i := sort.SearchStrings(p.Followed, name)
	return i < len(p.Followed) && p.Followed[i] == name
}

// Keep the reader's suggestions out of Items, which drives Home's
// pagination and public metadata. Reuse the menu's subscription snapshot.
func (p *page) homeCommunities() error {
	// Repeat the same shuffle and three draws for a reader throughout the
	// hour. Keep Followed sorted for the menu and Follows' binary search.
	h := fnv.New64a()
	h.Write([]byte(p.viewer()))
	r := rand.New(rand.NewPCG(h.Sum64(), uint64(p.Now/3600)))
	order := slices.Clone(p.Followed)
	r.Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })
	args := redis.Args{p.prefix, p.Now - 72*60*60, p.Now, r.Uint32(), r.Uint32(), r.Uint32()}.AddFlat(order)
	c := p.primary.Get()
	ids, err := redis.Int64s(homeCommunityIDs.Do(c, args...))
	c.Close()
	if err != nil || len(ids) == 0 {
		return err
	}
	stories, err := p.items(ids, "")
	if err != nil {
		return err
	}
	// A moderator or author may have removed a story since the lookup.
	for _, it := range stories {
		if it.Status == "live" && !it.OffTop && it.Story() && p.Follows(it.Sub) {
			p.CommunityStories = append(p.CommunityStories, it)
		}
	}
	return nil
}

// Merge bounded slices, never entire sorted sets. Publication sequence is
// unique across communities, so the last score makes a stable, cheap cursor.
func (p *page) following() error {
	if len(p.Followed) == 0 {
		return nil
	}
	max := "+inf"
	if raw := p.r.URL.Query().Get("before"); raw != "" {
		n, err := parseID(raw)
		if err != nil {
			return err
		}
		max = "(" + num(n)
	}
	var feeds []sequenceFeed
	for _, sub := range p.Followed {
		feeds = append(feeds, sequenceFeed{"new:" + sub, "-inf"})
	}
	ids, err := p.newestIDs(feeds, max)
	if err != nil {
		return err
	}
	if len(ids) > feedSize {
		ids = ids[:feedSize]
		p.Next = "/following?before=" + num(ids[feedSize-1].seq)
	}
	p.Items, err = p.items(itemIDs(ids), p.viewer())
	p.Items = liveItems(p.Items)
	return err
}

type sequenceFeed struct{ key, min string }
type feedEntry struct{ id, seq int64 }

func itemIDs(entries []feedEntry) []int64 {
	ids := make([]int64, len(entries))
	for i, entry := range entries {
		ids[i] = entry.id
	}
	return ids
}

// Merge only the leading rows of each stream. Limit the pipeline size
// and retain one page plus a lookahead even for long subscription lists.
func (s *store) newestIDs(feeds []sequenceFeed, before string) ([]feedEntry, error) {
	c := s.primary.Get()
	defer c.Close()
	var entries []feedEntry
	for batch := range slices.Chunk(feeds, 32) {
		for _, feed := range batch {
			if err := c.Send("ZREVRANGEBYSCORE", s.prefix+feed.key, before, feed.min, "WITHSCORES", "LIMIT", 0, feedSize+1); err != nil {
				return nil, err
			}
		}
		if err := c.Flush(); err != nil {
			return nil, err
		}
		for range batch {
			records, err := redis.Int64s(c.Receive())
			if err != nil {
				return nil, err
			}
			for i := 0; i < len(records); i += 2 {
				entries = append(entries, feedEntry{records[i], records[i+1]})
			}
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].seq > entries[j].seq })
		entries = slices.Compact(entries)
		entries = entries[:min(len(entries), feedSize+1)]
	}
	return entries, nil
}
