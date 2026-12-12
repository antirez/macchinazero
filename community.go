package main

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/gomodule/redigo/redis"
)

var (
	communityInfo    = script("community_info")
	communityUpgrade = script("community_upgrade")
)

const (
	proposalLifetime  = 7 * 86400
	directoryLifetime = 30 * 86400
	defaultBackers    = 9 // The proposer casts the first of ten votes.
)

// The same rules gate the invitation and the paid operation.
func validCommunity(name string) bool {
	switch name {
	case "www", "admin", "api", "static", "mail", "support", "root", "help", "login", "account", "submit", "macchinazero":
		return false
	}
	return communityName.MatchString(name)
}

type proposal struct {
	*request
	Name, Creator            string
	Founders                 []string
	Avatars                  []string
	Required, Count          int
	Opened, Started, Version int64
	Backed                   bool
}

func (pr proposal) Expires() int64 { return pr.Started + proposalLifetime }

func (pr proposal) Remaining() string {
	minutes := (pr.Expires() - pr.Now + 59) / 60
	if hours := minutes / 60; hours >= 24 {
		if hours%24 == 0 {
			return fmt.Sprintf("%dd left", hours/24)
		}
		return fmt.Sprintf("%dd %dh left", hours/24, hours%24)
	}
	if minutes%60 == 0 {
		return fmt.Sprintf("%dh left", minutes/60)
	}
	if minutes < 60 {
		return fmt.Sprintf("%dm left", minutes)
	}
	return fmt.Sprintf("%dh %02dm left", minutes/60, minutes%60)
}

func (pr proposal) IsCreator() bool {
	return pr.User != nil && pr.Creator == pr.User.Name
}

// An empty name selects all pending proposals. A single name can also
// return an open community, whose original list of founders is permanent.
func (p *page) communityRows(name string) ([]proposal, error) {
	c := p.primary.Get()
	defer c.Close()
	rows, err := redis.Values(communityInfo.Do(c, p.prefix, name, p.Now-proposalLifetime))
	if err != nil {
		return nil, err
	}
	out := make([]proposal, 0, len(rows))
	for _, raw := range rows {
		data, err := redis.Values(raw, nil)
		if err != nil {
			return nil, err
		}
		pr := proposal{request: p.request}
		if _, err := redis.Scan(data, &pr.Name, &pr.Opened, &pr.Started, &pr.Required, &pr.Version, &pr.Founders, &pr.Avatars); err != nil {
			return nil, err
		}
		if len(pr.Founders) == 0 {
			return nil, fmt.Errorf("community has no founders")
		}
		pr.Creator = pr.Founders[0]
		pr.Count = len(pr.Founders) - 1
		for _, member := range pr.Founders {
			if member == p.viewer() {
				pr.Backed = true
			}
		}
		out = append(out, pr)
	}
	return out, nil
}

func (p *page) community(name string) error {
	if !validCommunity(name) {
		return missing()
	}
	rows, err := p.communityRows(name)
	if err != nil {
		return err
	}
	p.Title = "#" + name
	if len(rows) == 0 {
		p.View = "unclaimed"
		p.Proposal = &proposal{request: p.request, Name: name, Required: p.Required}
		p.w.Header().Set("X-Robots-Tag", "noindex")
	} else if rows[0].Opened == 0 {
		p.View, p.Proposal = "pending", &rows[0]
	} else {
		p.Sub, p.Opened, p.Founders = name, rows[0].Opened, rows[0].Founders
		p.FounderAvatars = rows[0].Avatars
	}
	return nil
}

func (q *request) founding(path string, f url.Values) error {
	sub := strings.ToLower(strings.TrimSpace(f.Get("sub")))
	if !validCommunity(sub) {
		return bad("Choose an available name with 2–20 letters or digits.")
	}
	guard := f.Get("version")
	if path == "/propose" {
		// Cancelling frees the name. A retry of the original POST must
		// not silently start a second proposal and reserve funds again.
		nonce := f.Get("nonce")
		if _, ok := q.check(nonce, "propose", q.CSRF, q.Now, 3600); !ok {
			return bad("Reload the page before proposing a community.")
		}
		guard = digest(nonce)
	} else if _, err := parseID(guard); err != nil {
		return bad("Reload the page to see the current proposal.")
	}
	state, err := q.run(communities, path[1:], q.Now, q.viewer(), sub, q.Required, guard)
	if err != nil {
		return err
	}
	if state != "open" && f.Get("from") == "directory" {
		return q.redirect("/communities")
	}
	return q.redirect("/s/" + sub)
}
