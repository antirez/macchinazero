package main

import (
	"net/url"

	"github.com/gomodule/redigo/redis"
)

var inboxUpgrade = script("inbox_upgrade")

func (s *store) upgradeInbox() error {
	for {
		cursor, err := s.run(inboxUpgrade)
		if err != nil || cursor == "done" {
			return err
		}
	}
}

// Acknowledging a page removes entries from the unread index. Use an
// exclusive sequence cursor so those removals cannot skip the next page.
func (p *page) replies(n int64, args url.Values) error {
	if n == 1 && args.Get("show") != "all" {
		before := "+inf"
		if raw := args.Get("before"); raw != "" {
			seq, err := parseID(raw)
			if err != nil {
				return err
			}
			before = "(" + num(seq)
		}
		ids, err := redis.Int64s(p.do("ZREVRANGEBYSCORE", p.prefix+"alerts:"+p.viewer(), before, "-inf", "LIMIT", 0, feedSize+1))
		if err != nil {
			return err
		}
		if len(ids) > 0 || args.Get("show") == "unread" {
			p.Mode = "unread"
			p.Items, err = p.items(ids[:min(feedSize, len(ids))], p.viewer())
			if err != nil {
				return err
			}
			if len(ids) > feedSize {
				p.Next = "/replies?show=unread&before=" + num(p.Items[feedSize-1].Seq)
			}
			p.Items = liveItems(p.Items)
			return p.sources(false)
		}
	}
	return p.feed("replies:"+p.viewer(), n)
}
