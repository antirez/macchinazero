package main

import (
	"bytes"
	"encoding/xml"
	"html"
	"net/http"
	"strings"
	"time"

	"github.com/gomodule/redigo/redis"
)

const rssLimit = 50

// "rss" itself is a valid username and community name.
func isRSS(path string) bool {
	base, ok := strings.CutSuffix(path, "/rss")
	return ok && (base == "" || base == "/top" || base == "/comments" ||
		strings.HasPrefix(base, "/s/") || strings.HasPrefix(base, "/item/"))
}

type alternate struct{ Title, URL string }

func (p *page) Feeds() []alternate {
	switch p.View {
	case "thread":
		return []alternate{{"Comments on " + p.Title, p.origin + p.Path + "/rss"}}
	case "feed":
		if p.Sub != "" {
			base := p.origin + "/s/" + p.Sub
			return []alternate{{p.Title + " · New", base + "/rss"}, {p.Title + " · Top", base + "/top/rss"}}
		}
		return []alternate{
			{"Macchina Zero · New", p.origin + "/rss"},
			{"Macchina Zero · Top", p.origin + "/top/rss"},
			{"Macchina Zero · Comments", p.origin + "/comments/rss"},
		}
	}
	return nil
}

type rssDocument struct {
	XMLName     xml.Name  `xml:"rss"`
	Version     string    `xml:"version,attr"`
	Atom        string    `xml:"xmlns:atom,attr"`
	DC          string    `xml:"xmlns:dc,attr"`
	Title       string    `xml:"channel>title"`
	Link        string    `xml:"channel>link"`
	Description string    `xml:"channel>description"`
	Self        rssSelf   `xml:"channel>atom:link"`
	Items       []rssItem `xml:"channel>item"`
}

type rssSelf struct {
	URL  string `xml:"href,attr"`
	Rel  string `xml:"rel,attr"`
	Type string `xml:"type,attr"`
}

type rssItem struct {
	Title       string `xml:"title"`
	Link        string `xml:"link"`
	Comments    string `xml:"comments"`
	GUID        rssID  `xml:"guid"`
	Date        string `xml:"pubDate"`
	Author      string `xml:"dc:creator"`
	Community   string `xml:"category,omitempty"`
	Description string `xml:"description"`
}

type rssID struct {
	Permalink bool   `xml:"isPermaLink,attr"`
	Value     string `xml:",chardata"`
}

// Public feeds bypass session and guest-cookie handling. Keep the existing
// admission limits and share the HTML cache's bounded, revision-keyed storage.
func (q *request) rss() error {
	path := q.r.URL.Path
	rev, err := redis.String(q.do("GET", q.prefix+"revision"))
	if err != nil && err != redis.ErrNil {
		return err
	}
	key := "rss:" + rev + path
	data := q.cache.lookup(key, q.Now)
	if data == nil {
		feed, err := q.buildRSS(path)
		if err != nil || feed == nil {
			return err
		}
		data, err = xml.Marshal(feed)
		if err != nil {
			return err
		}
		data = append([]byte(xml.Header), data...)
		q.cache.put(key, q.Now, data)
	}
	h := q.w.Header()
	h.Set("Content-Type", "application/rss+xml; charset=utf-8")
	h.Set("Cache-Control", "public, no-cache")
	h.Set("ETag", `"`+digest(string(data))+`"`)
	http.ServeContent(q.w, q.r, "feed.xml", time.Time{}, bytes.NewReader(data))
	return nil
}

func (q *request) buildRSS(path string) (*rssDocument, error) {
	var key, title, pageURL string
	var story *item
	switch path {
	case "/rss":
		key, title, pageURL = "new", "New stories", "/new"
	case "/top/rss":
		key, title, pageURL = "rss:top", "Front page", "/"
	case "/comments/rss":
		key, title, pageURL = "comments", "Latest comments", "/comments"
	default:
		base := strings.TrimSuffix(path, "/rss")
		switch {
		case strings.HasPrefix(base, "/s/"):
			name, top := strings.CutSuffix(strings.TrimPrefix(base, "/s/"), "/top")
			if !validCommunity(name) {
				return nil, missing()
			}
			if _, err := redis.Float64(q.do("ZSCORE", q.prefix+"subs", name)); err == redis.ErrNil {
				return nil, missing()
			} else if err != nil {
				return nil, err
			}
			key, title, pageURL = "new:"+name, "#"+name+" · New stories", "/s/"+name+"?show=new"
			if top {
				key, title, pageURL = "rss:top:"+name, "#"+name+" · Front page", "/s/"+name
			}
		case strings.HasPrefix(base, "/item/"):
			id, err := parseID(strings.TrimPrefix(base, "/item/"))
			if err != nil {
				return nil, err
			}
			story, err = q.get(id, "")
			if err != nil {
				return nil, err
			}
			if story.Story() && story.Into != 0 {
				http.Redirect(q.w, q.r, "/item/"+num(story.Into)+"/rss", http.StatusMovedPermanently)
				return nil, nil
			}
			if !story.Story() || (story.Status != "live" && story.Status != "discussion") {
				return nil, missing()
			}
			key, title, pageURL = "thread:"+num(id), "Comments on "+story.Title, story.Link()
		default:
			return nil, missing()
		}
	}

	if err := q.refreshTop(key); err != nil {
		return nil, err
	}
	// Threads retain tombstones. Look past a bounded number of hidden
	// replies without ever scanning an entire discussion.
	limit := rssLimit
	if story != nil || key == "comments" {
		limit = commentBatch
	}
	ids, err := redis.Int64s(q.do("ZREVRANGE", q.prefix+key, 0, limit-1))
	if err != nil {
		return nil, err
	}
	items, err := q.items(ids, "")
	if err != nil {
		return nil, err
	}
	items = liveItems(items)
	items = items[:min(len(items), rssLimit)]
	if key == "comments" {
		p := page{request: q, Items: items}
		if err := p.sources(false); err != nil {
			return nil, err
		}
	}
	feed := &rssDocument{
		Version: "2.0", Atom: "http://www.w3.org/2005/Atom", DC: "http://purl.org/dc/elements/1.1/",
		Title: "Macchina Zero · " + title, Link: q.origin + pageURL,
		Description: title + " on Macchina Zero", Self: rssSelf{q.origin + path, "self", "application/rss+xml"},
	}
	for _, it := range items {
		if story != nil {
			it.Source = story
		}
		if !it.Story() && (it.Source == nil || (it.Source.Status != "live" && it.Source.Status != "discussion")) {
			continue
		}
		// Readers often sort by pubDate. A late promotion should arrive
		// with today's stories, even if it was submitted several days ago.
		published := it.Time
		if strings.HasPrefix(key, "rss:top") {
			published = it.TopAt
		}
		feed.Items = append(feed.Items, rssEntry(q.origin, it, published))
	}
	return feed, nil
}

func rssEntry(origin string, it *item, published int64) rssItem {
	local := origin + it.Link()
	entry := rssItem{
		Title: it.Title, Link: local, Comments: local, GUID: rssID{true, local},
		Date: time.Unix(published, 0).UTC().Format(time.RFC1123Z), Author: it.Author, Community: it.Sub,
	}
	if !it.Story() {
		entry.Title = it.Author + " on " + it.Source.Title
		// Moving a comment during a merge changes its URL but not its identity.
		entry.GUID = rssID{false, origin + "/comment/" + num(it.ID)}
		entry.Comments = origin + it.Source.Link()
	} else if it.URL != "" {
		entry.Link = it.URL
	}
	// The HTML renderer escapes user text. The XML encoder then escapes
	// that HTML as character data for readers that render descriptions.
	if it.Text != "" {
		entry.Description = strings.ReplaceAll(string(body(it.Text)), "\n", "<br>") + "<br><br>"
	}
	entry.Description += `<a href="` + html.EscapeString(entry.Comments) + `">Discussion on Macchina Zero</a>`
	return entry
}

type opmlDocument struct {
	XMLName xml.Name   `xml:"opml"`
	Version string     `xml:"version,attr"`
	Title   string     `xml:"head>title"`
	Feeds   []opmlFeed `xml:"body>outline"`
}

type opmlFeed struct {
	Type string `xml:"type,attr"`
	Text string `xml:"text,attr"`
	XML  string `xml:"xmlUrl,attr"`
	HTML string `xml:"htmlUrl,attr"`
}

// The download is private. Every subscription inside it is a public URL.
func (q *request) opml() error {
	if q.User == nil {
		return q.loginRedirect()
	}
	p := page{request: q}
	if err := p.subscriptions(); err != nil {
		return err
	}
	doc := opmlDocument{Version: "2.0", Title: "Macchina Zero · Following"}
	for _, name := range p.Followed {
		base := q.origin + "/s/" + name
		doc.Feeds = append(doc.Feeds, opmlFeed{"rss", "Macchina Zero · #" + name, base + "/rss", base})
	}
	data, err := xml.Marshal(doc)
	if err != nil {
		return err
	}
	q.w.Header().Set("Content-Type", "text/x-opml; charset=utf-8")
	q.w.Header().Set("Content-Disposition", `attachment; filename="macchinazero.opml"`)
	_, err = q.w.Write(append([]byte(xml.Header), data...))
	return err
}
