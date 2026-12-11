package main

import (
	"net/url"

	"github.com/gomodule/redigo/redis"
)

var inboxUpgrade = script("inbox_upgrade")

// The envelope opens unread comment replies first. Once caught up, stay
// in the same conversation history. Story responses are always opt-in.
func (p *page) replies(n int64, args url.Values) error {
	show := args.Get("show")
	if show == "all" {
		p.Mode = "all"
		return p.feed("replies:"+p.viewer(), n)
	}
	if n == 1 && (show == "" || show == "unread") {
		// Read receipts shrink the unread index. An exclusive sequence
		// cursor keeps the next page stable as the current page is read.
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
		if len(ids) > 0 || show == "unread" {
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
	p.Mode = "comments"
	return p.feed("direct:"+p.viewer(), n)
}

func (p *page) HasUnreadOnPage() bool {
	for _, it := range p.Items {
		if it.Unread {
			return true
		}
	}
	return false
}
