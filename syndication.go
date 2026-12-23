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
		return []alternate{{p.lang.text("rss.thread", p.Title), p.origin + p.Story.Link() + "/rss"}}
	case "feed":
		if p.Sub != "" {
			base := p.origin + "/s/" + p.Sub
			return []alternate{
				{communityLabel(p.Sub) + " · " + p.lang.text("title.new"), base + "/rss"},
				{communityLabel(p.Sub) + " · " + p.lang.text("title.top"), base + "/top/rss"},
				{communityLabel(p.Sub) + " · " + p.lang.text("title.comments"), base + "/comments/rss"},
			}
		}
		return []alternate{
			{"Macchina Zero · " + p.lang.text("title.new"), p.origin + "/rss"},
			{"Macchina Zero · " + p.lang.text("title.top"), p.origin + "/top/rss"},
			{"Macchina Zero · " + p.lang.text("title.comments"), p.origin + "/comments/rss"},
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
	Language    string    `xml:"channel>language"`
	Self        rssSelf   `xml:"channel>atom:link"`
	Image       rssImage  `xml:"channel>image"`
	Items       []rssItem `xml:"channel>item"`
}

type rssImage struct {
	URL    string `xml:"url"`
	Title  string `xml:"title"`
	Link   string `xml:"link"`
	Width  int    `xml:"width"`
	Height int    `xml:"height"`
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

// Map public feeds to the same indexes as the corresponding HTML pages.
// An item feed accepts only a numeric story ID, never a slug.
func rssIndex(path string) (string, error) {
	base := strings.TrimSuffix(path, "/rss")
	if raw, ok := strings.CutPrefix(base, "/item/"); ok {
		if _, err := parseID(raw); err != nil {
			return "", err
		}
		return "thread:" + raw, nil
	}
	var suffix string
	if rest, ok := strings.CutPrefix(base, "/s/"); ok {
		name, kind, slash := strings.Cut(rest, "/")
		if !validCommunity(name) || (slash && kind == "") {
			return "", missing()
		}
		suffix = ":" + name
		base = ""
		if slash {
			base = "/" + kind
		}
	}
	switch base {
	case "":
		return "new" + suffix, nil
	case "/top", "/comments":
		return base[1:] + suffix, nil
	}
	return "", missing()
}

// Public feeds bypass session and guest-cookie handling.
func (q *request) rss(index string) error {
	path := q.r.URL.Path
	data := q.cache.lookup(&q.public, q.Now)
	if data == nil {
		feed, err := q.buildRSS(path, index)
		if err != nil || feed == nil {
			return err
		}
		data, err = xml.Marshal(feed)
		if err != nil {
			return err
		}
		data = append([]byte(xml.Header), data...)
		q.cache.put(q.public, q.Now, data)
	}
	h := q.w.Header()
	h.Set("Content-Type", "application/rss+xml; charset=utf-8")
	h.Set("Cache-Control", "public, no-cache")
	h.Set("ETag", `"`+digest(string(data))+`"`)
	http.ServeContent(q.w, q.r, "feed.xml", time.Time{}, bytes.NewReader(data))
	return nil
}

func (q *request) buildRSS(path, key string) (*rssDocument, error) {
	var title, pageURL string
	var story *item
	kind, sub, _ := strings.Cut(key, ":")
	if kind == "thread" {
		id := number(sub)
		var err error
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
		title, pageURL = q.lang.text("rss.thread", q.lang.storyTitle(story)), story.Link()
	} else {
		if err := q.checkCommunity(sub); err != nil {
			return nil, err
		}
		base := ""
		if sub != "" {
			title, base = communityLabel(sub)+" · ", "/s/"+sub
		}
		switch kind {
		case "new":
			title, pageURL = title+q.lang.text("rss.new"), base+"?show=new"
			if sub == "" {
				pageURL = "/new"
			}
		case "top":
			// Top syndicates first appearances, not the current ranking.
			key, title, pageURL = "rss:"+key, title+q.lang.text("rss.top"), base
			if sub == "" {
				pageURL = "/"
			}
		case "comments":
			title, pageURL = title+q.lang.text("rss.comments"), base+"?show=comments"
			if sub == "" {
				pageURL = "/comments"
			}
		}
	}

	if err := q.refreshTop(key); err != nil {
		return nil, err
	}
	// Threads retain tombstones. Look past a bounded number of hidden
	// replies without ever scanning an entire discussion.
	limit := rssLimit
	comments := kind == "comments"
	if story != nil || comments {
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
	q.preparePreviews(items, true)
	if comments {
		p := page{request: q, Items: items}
		if err := p.sources(false); err != nil {
			return nil, err
		}
	}
	feed := &rssDocument{
		Version: "2.0", Atom: "http://www.w3.org/2005/Atom", DC: "http://purl.org/dc/elements/1.1/",
		Title: "Macchina Zero · " + title, Link: q.origin + pageURL,
		Description: q.lang.text("meta.on", title), Language: q.lang.code(), Self: rssSelf{q.origin + path, "self", "application/rss+xml"},
	}
	feed.Image = rssImage{q.origin + "/static/rss.png", feed.Title, feed.Link, 96, 96}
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
		feed.Items = append(feed.Items, q.rssEntry(it, published))
	}
	return feed, nil
}

func (q *request) rssEntry(it *item, published int64) rssItem {
	l, origin := q.lang, q.origin
	local := origin + it.Link()
	entry := rssItem{
		Title: it.Title, Link: local, Comments: local, GUID: rssID{true, local},
		Date: time.Unix(published, 0).In(q.siteLocation()).Format(time.RFC1123Z), Author: it.Byline(), Community: it.Sub,
	}
	if !it.Story() {
		entry.Title = l.text("rss.by", entry.Author, l.storyTitle(it.Source))
		// Moving a comment during a merge changes its URL but not its identity.
		entry.GUID = rssID{false, origin + "/comment/" + num(it.ID)}
		entry.Comments = origin + it.Source.Link()
	} else if it.URL != "" {
		entry.Link = it.URL
	}
	// The HTML renderer escapes user text. The XML encoder then escapes
	// that HTML as character data for readers that render descriptions.
	if it.Text != "" {
		description := strings.ReplaceAll(string(it.BodyHTML()), `href="/`, `href="`+html.EscapeString(origin)+`/`)
		entry.Description = strings.ReplaceAll(description, "\n", "<br>") + "<br><br>"
	}
	label := l.text("rss.discussion")
	if it.article {
		label = l.text("rss.full")
	}
	entry.Description += `<a href="` + html.EscapeString(entry.Comments) + `">` + html.EscapeString(label) + "</a>"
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
	doc := opmlDocument{Version: "2.0", Title: "Macchina Zero · " + q.lang.text("title.following")}
	for _, name := range p.Followed {
		base := q.origin + "/s/" + name
		doc.Feeds = append(doc.Feeds, opmlFeed{"rss", "Macchina Zero · " + communityLabel(name), base + "/rss", base})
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
