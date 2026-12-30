package main

import "github.com/gomodule/redigo/redis"

var logPage = script("log_page")

type moderationEntry struct {
	Time       int64
	By, Action string
	ID, Other  int64
	Target     string
}

// Home uses the empty suffix, distinct from a community named /home.
func (p *page) moderationLog(n int64) error {
	p.Sub = p.r.URL.Query().Get("sub")
	p.View, p.Title = "modlog", p.lang.text("title.home_moderation_log")
	if err := p.checkCommunity(p.Sub); err != nil {
		return err
	}
	if p.Sub != "" {
		p.Title = p.lang.text("title.moderation_log_for", communityLabel(p.Sub))
	}
	c := p.primary.Get()
	defer c.Close()
	rows, err := redis.Values(logPage.Do(c, p.prefix, p.Sub, (n-1)*feedSize, feedSize))
	if err != nil {
		return err
	}
	for _, raw := range rows[:min(len(rows), feedSize)] {
		fields, err := redis.Values(raw, nil)
		if err != nil {
			return err
		}
		var e moderationEntry
		if _, err := redis.Scan(fields, &e.Time, &e.By, &e.Action, &e.ID, &e.Other, &e.Target); err != nil {
			return err
		}
		p.Decisions = append(p.Decisions, e)
	}
	p.pageLinks(len(rows) > feedSize, n)
	return nil
}
