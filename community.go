package main

import (
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/gomodule/redigo/redis"
)

var (
	communityInfo    = script("community_info", "authority")
	setDescription   = script("description", "authority", "modlog")
	communityUpgrade = script("community_upgrade")
	directoryUpgrade = script("directory_upgrade", "front")
	directoryPage    = script("directory")
	communitySearch  = script("community_search")
	commentUpgrade   = script("community_comments")
)

const (
	proposalLifetime  = 7 * 86400
	directoryLifetime = 7 * 86400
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

// Home has no name. An open community can still receive stories even
// after it has dropped out of the public directory.
func (q *request) checkCommunity(sub string) error {
	if sub == "" {
		return nil
	}
	if !validCommunity(sub) {
		return missing()
	}
	_, err := redis.String(q.do("ZSCORE", q.prefix+"subs", sub))
	if err == redis.ErrNil {
		return missing()
	}
	return err
}

// Keep the destination in the URL so two tabs can post independently.
// Reject old forms with a selector instead of silently posting to Home.
func (q *request) postingCommunity(form url.Values) (string, error) {
	if form.Has("sub") {
		return "", bad("This form is out of date. Open the community and select Submit again.")
	}
	args, err := url.ParseQuery(q.r.URL.RawQuery)
	if err != nil || len(args["sub"]) > 1 {
		return "", bad("Invalid community.")
	}
	sub := args.Get("sub")
	return sub, q.checkCommunity(sub)
}

type communityEntry struct {
	Name  string
	Posts int64
}

func (p *page) loadDirectory() error {
	c := p.primary.Get()
	defer c.Close()
	rows, err := redis.Values(directoryPage.Do(c, p.prefix, p.Now-directoryLifetime))
	if err != nil {
		return err
	}
	if err := redis.ScanSlice(rows, &p.Directory); err != nil {
		return err
	}
	for i := range p.Directory {
		p.Directory[i].Posts = -p.Directory[i].Posts // Redis orders by negative count.
	}
	return nil
}

func (p *page) searchCommunities(n int64) error {
	prefix := strings.ToLower(p.Query)
	prefix = strings.TrimPrefix(strings.TrimPrefix(prefix, "/s/"), "/")
	if prefix == "" || len(prefix) > 20 {
		return nil
	}
	c := p.primary.Get()
	defer c.Close()
	rows, err := redis.Values(communitySearch.Do(c, p.prefix, prefix, (n-1)*feedSize, feedSize+1))
	if err != nil {
		return err
	}
	if err := redis.ScanSlice(rows, &p.Directory); err != nil {
		return err
	}
	p.pageLinks(len(p.Directory) > feedSize, n)
	p.Directory = p.Directory[:min(len(p.Directory), feedSize)]
	return nil
}

type proposal struct {
	*request
	Name, Creator, Description string
	Founders, Originals        []string
	Avatars                    []string
	Required, Count            int
	Opened, Started, Version   int64
	Backed                     bool
}

func (pr proposal) VotesNeeded() int { return pr.Required - pr.Count }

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
		if _, err := redis.Scan(data, &pr.Name, &pr.Opened, &pr.Started, &pr.Required,
			&pr.Version, &pr.Founders, &pr.Avatars, &pr.Description, &pr.Originals); err != nil {
			return nil, err
		}
		if pr.Opened != 0 {
			out = append(out, pr)
			continue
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
	p.Title = communityLabel(name)
	if len(rows) == 0 {
		p.View = "unclaimed"
		p.Proposal = &proposal{request: p.request, Name: name, Required: p.Required}
		p.w.Header().Set("X-Robots-Tag", "noindex")
	} else if rows[0].Opened == 0 {
		p.View, p.Proposal = "pending", &rows[0]
	} else {
		p.communityBanner(&rows[0])
	}
	return nil
}

// A discussion shares the community header but keeps its own title and view.
func (p *page) communityBanner(sub *proposal) {
	p.Sub, p.Opened, p.Description = sub.Name, sub.Opened, sub.Description
	p.Founders, p.FounderAvatars = sub.Founders, sub.Avatars
	if len(sub.Originals) > 0 {
		p.Creator = sub.Originals[0]
		if !slices.Equal(sub.Originals, sub.Founders) {
			p.Originals = sub.Originals
		}
	}
}

// Discussions and role pages share the banner of an open community.
func (p *page) communityHeader(sub string) error {
	if sub == paradeSub {
		p.Sub = sub
		return nil
	}
	if sub == "" {
		return nil
	}
	if err := p.community(sub); err != nil {
		return err
	}
	if p.Proposal != nil {
		return missing()
	}
	return nil
}

func communityReturn(f url.Values) string {
	if next := localPath(f.Get("next")); strings.HasPrefix(next, "/item/") {
		return next
	}
	path := "/s/" + f.Get("sub")
	if show := f.Get("show"); show == "new" || show == "comments" {
		path += "?show=" + show
	}
	return path
}

func (q *request) changeDescription(f url.Values) error {
	sub := f.Get("sub")
	if !validCommunity(sub) || !q.User.CanModerate(sub) {
		return missing()
	}
	if !f.Has("previous") || !f.Has("description") {
		return bad("Reload the community before editing its description.")
	}
	text := f.Get("description")
	if text != "" && (!validText(text, 80) || strings.ContainsAny(text, "\r\n\t\u2028\u2029")) {
		return bad("Use a single line of up to 80 characters.")
	}
	if _, err := q.run(setDescription, q.Now, q.viewer(), sub, f.Get("previous"), strings.TrimSpace(text)); err != nil {
		return err
	}
	return q.redirect(communityReturn(f))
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
