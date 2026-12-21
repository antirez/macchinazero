package main

import (
	"io"
	"net/url"
	"strings"
)

// Reuse the publication cursor the reader actually saw. A ranked Top page
// gets its boundary from the ranking script and threads already have one.
func (p *page) UpdatesURL() string {
	if p.Prev != "" || p.r.URL.Query().Has("before") {
		return ""
	}
	var feed string
	switch {
	case p.View == "thread":
		feed = "thread:" + num(p.Story.ID)
	case p.View != "feed":
		return ""
	case p.Path == "/following":
		feed = "following"
	case p.Path == "/comments" || p.Sub != "" && p.Mode == "comments":
		feed = "comments"
	case p.Path == "/" || p.Path == "/new" || p.Sub != "" && p.Path == "/s/"+p.Sub:
		feed = "new"
	default:
		return ""
	}
	if p.Sub != "" && (feed == "comments" || feed == "new") {
		feed += ":" + p.Sub
	}
	after := p.Latest
	if p.View == "feed" && after == 0 {
		for _, it := range p.Items {
			after = max(after, it.Seq)
		}
	}
	return "/updates?feed=" + feed + "&after=" + num(after)
}

var countUpdates = script("updates", "visible")

func (q *request) feedUpdates(args url.Values) error {
	feed, raw := args.Get("feed"), args.Get("after")
	if raw != "0" {
		if _, err := parseID(raw); err != nil {
			return missing()
		}
	}
	kind, id, scoped := strings.Cut(feed, ":")
	switch kind {
	case "new", "comments":
		if scoped && !validCommunity(id) {
			return missing()
		}
	case "following":
		if scoped || q.User == nil {
			return missing()
		}
	case "thread":
		if _, err := parseID(id); err != nil {
			return missing()
		}
	default:
		return missing()
	}
	count, err := q.run(countUpdates, feed, raw, q.viewer())
	if err != nil {
		return err
	}
	q.w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	q.w.Header().Set("X-Robots-Tag", "noindex")
	_, err = io.WriteString(q.w, count)
	return err
}
