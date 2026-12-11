package main

import (
	"net/url"

	"github.com/gomodule/redigo/redis"
)

var homeUpgrade = script("home_upgrade", "front")
var topStories = script("top", "front")

func (p *page) topIDs(feed string, start int64) ([]int64, error) {
	c := p.primary.Get()
	defer c.Close()
	ids, err := redis.Int64s(topStories.Do(c, p.prefix, feed, start))
	if err != nil {
		return nil, err
	}
	p.PinID = ids[0]
	return ids[1:], nil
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
	p.Pin = &pinSlot{Feed: feed, Label: "Top"}
	if story.Sub != "" {
		p.Pin.Label = "#" + story.Sub
	}
	if id == story.ID {
		p.Pin.Current = story
	} else if id != 0 {
		p.Pin.Current, err = p.get(id, "")
		return err
	}
	return nil
}

func (q *request) changePin(story *item, f url.Values) error {
	feed := story.topFeed()
	if f.Get("feed") != feed {
		return bad("Choose the story’s own feed.")
	}
	next := "/"
	if story.Sub != "" {
		next = "/s/" + story.Sub
	}
	_, err := q.run(moderate, f.Get("decision"), q.Now, q.viewer(), story.ID,
		feed, f.Get("previous"), f.Get("version"))
	if err != nil {
		return err
	}
	return q.redirect(next)
}
