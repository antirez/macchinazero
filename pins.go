package main

import (
	"net/url"

	"github.com/gomodule/redigo/redis"
)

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

// Only the main feed and the story's own community can feature it.
// The moderation form shows the title that each action would displace.
type pinSlot struct {
	Feed, Label string
	Current     *item
}

func (p *page) loadPins(story *item, preview bool) error {
	slots := []pinSlot{{Feed: "top", Label: "Top"}}
	if story.Sub != "" {
		slots = append(slots, pinSlot{Feed: "top:" + story.Sub, Label: "#" + story.Sub})
	}
	for _, slot := range slots {
		id, err := redis.Int64(p.do("HGET", p.prefix+"pins", slot.Feed))
		if err != nil && err != redis.ErrNil {
			return err
		}
		if id == story.ID {
			p.PinID = id
			slot.Current = story
			if !preview {
				return nil
			}
		} else if preview && id != 0 {
			slot.Current, err = p.get(id, "")
			if err != nil {
				return err
			}
		}
		if preview {
			p.Pins = append(p.Pins, slot)
		}
	}
	return nil
}

func (q *request) changePin(story *item, f url.Values) error {
	feed := f.Get("feed")
	next := "/"
	if feed != "top" {
		if story.Sub == "" || feed != "top:"+story.Sub {
			return bad("Choose a feed containing this story.")
		}
		next = "/s/" + story.Sub
	}
	_, err := q.run(moderate, f.Get("decision"), q.Now, q.viewer(), story.ID,
		feed, f.Get("previous"), f.Get("version"))
	if err != nil {
		return err
	}
	return q.redirect(next)
}
