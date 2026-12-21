package main

import (
	"net/url"
	"strings"

	"github.com/gomodule/redigo/redis"
)

var homeUpgrade = script("home_upgrade", "front")
var topStories = script("top", "front")

// New and RSS readers also keep their community's Top index current.
// The Top HTML path does this in the same script that selects the page.
func (q *request) refreshTop(key string) error {
	switch {
	case key == "new" || strings.HasPrefix(key, "new:"):
		key = "top" + strings.TrimPrefix(key, "new")
	case key == "rss:top" || strings.HasPrefix(key, "rss:top:"):
		key = strings.TrimPrefix(key, "rss:")
	default:
		return nil
	}
	_, err := q.run(topStories, key, "refresh", q.Now)
	return err
}

func (p *page) topIDs(feed string, start int64) ([]int64, error) {
	c := p.primary.Get()
	defer c.Close()
	ids, err := redis.Int64s(topStories.Do(c, p.prefix, feed, start, p.Now))
	if err != nil {
		return nil, err
	}
	p.PinID, p.Latest = ids[0], ids[1]
	return ids[2:], nil
}

// A story can only be featured on its own Top page.
type pinSlot struct {
	Feed, Label string
	Current     *item
}

func (it *item) topFeed() string {
	if it.Sub != "" {
		return "top:" + it.Sub
	}
	return "top"
}

func (p *page) loadPins(story *item, preview bool) error {
	feed := story.topFeed()
	id, err := redis.Int64(p.do("HGET", p.prefix+"pins", feed))
	if err != nil && err != redis.ErrNil {
		return err
	}
	if id == story.ID {
		p.PinID = id
	}
	if !preview {
		return nil
	}
	p.Pin = &pinSlot{Feed: feed, Label: p.lang.text("title.top")}
	if story.Sub != "" {
		p.Pin.Label = communityLabel(story.Sub)
	}
	if id == story.ID {
		p.Pin.Current = story
	} else if id != 0 {
		p.Pin.Current, err = p.get(id, "")
		return err
	}
	return nil
}

func (q *request) changePlacement(story *item, f url.Values) error {
	feed := story.topFeed()
	if !story.Story() || f.Get("feed") != feed {
		return bad("Choose the story’s own feed.")
	}
	op := f.Get("decision")
	_, err := q.run(moderate, op, q.Now, q.viewer(), story.ID,
		feed, f.Get("previous"), f.Get("version"))
	if err != nil {
		return err
	}
	// A story may be several pages down even after it rejoins the ranking.
	if op == "exclude" || op == "restore" {
		path := "/review?id=" + num(story.ID)
		if f.Has("sub") && f.Get("sub") == story.Sub {
			path += "&sub=" + url.QueryEscape(story.Sub)
		}
		return q.redirect(path)
	}
	if story.Sub != "" {
		return q.redirect("/s/" + story.Sub)
	}
	return q.redirect("/")
}
