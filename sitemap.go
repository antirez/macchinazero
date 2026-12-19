package main

import (
	"bytes"
	"encoding/xml"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/gomodule/redigo/redis"
)

const (
	sitemapStories = 512
	sitemapLimit   = 50000 // Maximum number of entries in a sitemap index.
)

type sitemapLocation struct {
	Loc string `xml:"loc"`
}

type sitemapIndex struct {
	XMLName xml.Name          `xml:"http://www.sitemaps.org/schemas/sitemap/0.9 sitemapindex"`
	Maps    []sitemapLocation `xml:"sitemap"`
}

type sitemapURLs struct {
	XMLName xml.Name          `xml:"http://www.sitemaps.org/schemas/sitemap/0.9 urlset"`
	URLs    []sitemapLocation `xml:"url"`
}

func isSitemap(path string) bool {
	return path == "/sitemap.xml" || strings.HasPrefix(path, "/sitemap-") && strings.HasSuffix(path, ".xml")
}

// Keep child maps at the root so they can reference both /s/ and /item/.
// Each live story belongs to exactly one chronological feed.
func sitemapFeed(sub string) string {
	if sub == "" {
		return "new"
	}
	return "new:" + sub
}

func (q *request) sitemap() error {
	data, err := q.sitemapData()
	if err != nil {
		return err
	}
	h := q.w.Header()
	h.Set("Content-Type", "application/xml; charset=utf-8")
	h.Set("Cache-Control", "public, no-cache")
	h.Set("ETag", `"`+digest(string(data))+`"`)
	http.ServeContent(q.w, q.r, "sitemap.xml", time.Time{}, bytes.NewReader(data))
	return nil
}

func (q *request) sitemapData() ([]byte, error) {
	path := q.r.URL.Path
	// The index counts stories in every community. Reuse it until the
	// community list or a story count changes. Child maps share the New
	// feed revision so title edits also invalidate cached permalinks.
	feed := "sitemap"
	var sub string
	var n int64
	var err error
	if path != "/sitemap.xml" {
		raw := strings.TrimSuffix(strings.TrimPrefix(path, "/sitemap-"), ".xml")
		var page string
		var ok bool
		sub, page, ok = strings.Cut(raw, "-")
		if !ok {
			sub, page = "", raw
		} else if !validCommunity(sub) {
			return nil, missing()
		}
		n, err = parseID(page)
		if err != nil || n > sitemapLimit {
			return nil, missing()
		}
		feed = sitemapFeed(sub)
	}
	if err := q.checkAccess(feed); err != nil {
		return nil, err
	}
	if data := q.cache.lookup(&q.public, q.Now); data != nil {
		return data, nil
	}
	var doc any
	if path == "/sitemap.xml" {
		doc, err = q.sitemapIndex()
	} else {
		doc, err = q.sitemapPage(sub, n)
	}
	if err != nil {
		return nil, err
	}
	data, err := xml.Marshal(doc)
	if err != nil {
		return nil, err
	}
	data = append([]byte(xml.Header), data...)
	q.cache.put(q.public, q.Now, data)
	return data, nil
}

// The activity directory drops quiet communities. Use the complete list
// of approved communities, including those without a first story yet.
func (q *request) sitemapIndex() (*sitemapIndex, error) {
	subs, err := redis.Strings(q.do("ZRANGE", q.prefix+"subs", 0, sitemapLimit-1))
	if err != nil {
		return nil, err
	}
	index := &sitemapIndex{}
	c := q.primary.Get()
	defer c.Close()
	for batch := range slices.Chunk(append([]string{""}, subs...), 128) {
		for _, sub := range batch {
			if err := c.Send("ZCARD", q.prefix+sitemapFeed(sub)); err != nil {
				return nil, err
			}
		}
		if err := c.Flush(); err != nil {
			return nil, err
		}
		for _, sub := range batch {
			count, err := redis.Int64(c.Receive())
			if err != nil {
				return nil, err
			}
			base := q.origin + "/sitemap-"
			if sub != "" {
				base += sub + "-"
			}
			pages := max(1, (count+sitemapStories-1)/sitemapStories)
			if int64(len(index.Maps))+pages > sitemapLimit {
				return nil, errors.New("sitemap index exceeds the protocol limit")
			}
			for n := int64(1); n <= pages; n++ {
				index.Maps = append(index.Maps, sitemapLocation{base + num(n) + ".xml"})
			}
		}
	}
	return index, nil
}

func (q *request) sitemapPage(sub string, n int64) (*sitemapURLs, error) {
	if err := q.checkCommunity(sub); err != nil {
		return nil, err
	}
	set := &sitemapURLs{}
	add := func(path string) { set.URLs = append(set.URLs, sitemapLocation{q.origin + path}) }
	if n == 1 {
		if sub == "" {
			for _, path := range []string{"/", "/new", "/comments", "/communities", "/about", "/privacy", "/modlog"} {
				add(path)
			}
		} else {
			add("/s/" + sub)
		}
	}
	// Oldest first keeps previous pages stable as stories are published.
	start := (n - 1) * sitemapStories
	ids, err := redis.Int64s(q.do("ZRANGE", q.prefix+sitemapFeed(sub), start, start+sitemapStories-1))
	if err != nil {
		return nil, err
	}
	// Bound memory even if a page contains hundreds of long-form stories.
	for batch := range slices.Chunk(ids, 64) {
		items, err := q.items(batch, "")
		if err != nil {
			return nil, err
		}
		for _, it := range items {
			if it.Story() && it.Status == "live" && it.Sub == sub && it.Into == 0 {
				add(it.Permalink())
			}
		}
	}
	if len(set.URLs) == 0 {
		return nil, missing()
	}
	return set, nil
}
