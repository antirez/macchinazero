package main

import (
	"net/url"
	"slices"
	"strings"

	"github.com/gomodule/redigo/redis"
)

var localPageTitles = map[string]string{
	"/new": "title.new", "/comments": "title.comments", "/communities": "title.communities",
	"/about": "title.about", "/privacy": "title.privacy", "/server": "title.server_info",
	"/search": "title.search_stories", "/modlog": "title.home_moderation_log",
	"/miniere/leaderboard": "miniere.leaderboard_title",
}

// Only public destinations have previews. Match the router, including the
// www alias, community shortcuts and old slugs. Keep the actual href intact.
func internalTarget(u, site *url.URL) string {
	if u.User != nil || u.EscapedPath() != u.Path {
		return ""
	}
	port := u.Port()
	if site.Port() != port && !(site.Port() == "" && (u.Scheme == "https" && port == "443" || u.Scheme == "http" && port == "80")) {
		return ""
	}
	path := u.Path
	if path == "" {
		path = "/"
	}
	host, local := strings.ToLower(u.Hostname()), strings.ToLower(site.Hostname())
	if host != local && host != "www."+local {
		if sub, ok := strings.CutSuffix(host, "."+local); ok && validCommunity(sub) && path == "/" {
			return "/s/" + sub
		}
		return ""
	}
	if path == "/modlog" {
		if sub := u.Query().Get("sub"); sub != "" {
			if validCommunity(sub) {
				return "/modlog/" + sub
			}
			return ""
		}
	}
	switch {
	case path == "/" || path == "/miniere" || localPageTitles[path] != "":
		return path
	case strings.HasPrefix(path, "/item/"):
		id, err := parseStoryPath(path)
		if _, queryErr := threadQuery(u.Query()); err == nil && queryErr == nil {
			return "/item/" + num(id)
		}
	case strings.HasPrefix(path, "/u/") && username.MatchString(path[3:]):
		return path
	case strings.HasPrefix(path, "/s/") && validCommunity(path[3:]):
		return path
	}
	return ""
}

var localIcon = func() string {
	data, _ := files.ReadFile("web/favicon.ico")
	return linkIcon(data)
}()

// Store only the reference. Resolve current public titles once per document,
// never from the pasted slug or another user's private view. Do not follow
// links in the destination's text, even when two stories link to each other.
func (q *request) preparePreviews(items []*item, includeStories bool, extra ...*item) {
	type reference struct {
		it           *item
		page, target string
	}
	var refs []reference
	var external []reference
	keys := make(map[string]bool)
	var targets []string
	titles := make(map[string]string)
	var collect func(*item)
	collect = func(it *item) {
		if it == nil {
			return
		}
		for page, link := range it.smart {
			if link.Ref != "" {
				q.public.linked = true
				external = append(external, reference{it, page, link.Ref})
				keys[link.Ref] = true
				continue
			}
			target := link.Local
			if target == "" {
				continue
			}
			refs = append(refs, reference{it, page, target})
			if _, seen := titles[target]; seen {
				continue
			}
			switch {
			case target == "/":
				titles[target] = "Macchina Zero"
			case target == "/miniere":
				titles[target] = "Miniere"
			case localPageTitles[target] != "":
				titles[target] = q.lang.text(localPageTitles[target])
			default:
				if strings.HasPrefix(target, "/item/") {
					q.public.linked = true
				}
				titles[target] = ""
				targets = append(targets, target)
			}
		}
		for _, child := range it.Children {
			collect(child)
		}
	}
	for _, it := range extra {
		collect(it)
	}
	for _, it := range items {
		// In story listings only the headline is rendered.
		if includeStories || !it.Story() {
			collect(it)
		}
	}
	if len(external) != 0 {
		records, _ := q.cachedPreviews(keys)
		for _, ref := range external {
			ref.it.smart[ref.page] = records.preview(ref.target)
		}
	}
	for batch := range slices.Chunk(targets, commentBatch) {
		q.localTitles(batch, titles)
	}
	for _, ref := range refs {
		title := titles[ref.target]
		if title != "" && strings.Contains(ref.page, "?") {
			title = q.lang.filteredTitle(ref.page, title)
		}
		ref.it.smart[ref.page] = smartLink{Local: ref.target, Title: title, Icon: localIcon}
	}
}

func (l locale) filteredTitle(page, title string) string {
	u, err := url.Parse(page)
	if err != nil {
		return title
	}
	show := u.Query().Get("show")
	switch {
	case strings.HasPrefix(u.Path, "/s/") && show == "new":
		return l.text("title.community_new", title)
	case strings.HasPrefix(u.Path, "/s/") && show == "comments":
		return l.text("title.community_comments", title)
	case strings.HasPrefix(u.Path, "/u/") && show == "stories":
		return l.text("title.stories_by", title)
	case strings.HasPrefix(u.Path, "/u/") && show == "comments":
		return l.text("title.comments_by", title)
	case u.Path == "/modlog" && u.Query().Get("sub") != "":
		return l.text("title.moderation_log_for", title)
	}
	return title
}

var localLinkTargets = script("local_links", "visible")

// The primary knows which targets are public and holds edited titles.
// Fetch original titles in bounded batches from their body shards. A failed
// lookup leaves the URL readable without preventing the page from loading.
func (q *request) localTitles(targets []string, titles map[string]string) {
	c := q.primary.Get()
	args := redis.Args{}.Add(q.prefix).Add(q.Now - proposalLifetime).AddFlat(targets)
	rows, err := redis.Values(localLinkTargets.Do(c, args...))
	c.Close()
	if err != nil {
		return
	}
	type result struct {
		Target string
		ID     int64
		Title  string
	}
	var found []result
	if err := redis.ScanSlice(rows, &found); err != nil {
		return
	}
	bodies := make(map[int64]*item)
	groups := make(map[*shard][]*item)
	for _, row := range found {
		if row.ID == 0 || row.Title != "" || bodies[row.ID] != nil {
			continue
		}
		it := &item{ID: row.ID, Root: row.ID}
		bodies[row.ID] = it
		d := q.bodyShard(it)
		groups[d] = append(groups[d], it)
	}
	for d, group := range groups {
		if err := q.loadBodies(d, group); err != nil {
			for _, it := range group {
				delete(bodies, it.ID)
			}
		}
	}
	for _, row := range found {
		if it := bodies[row.ID]; it != nil {
			row.Title = it.Title
		}
		titles[row.Target] = row.Title
	}
}
