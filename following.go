package main

import (
	"sort"

	"github.com/gomodule/redigo/redis"
)

func (p *page) subscriptions() error {
	names, err := redis.Strings(p.do("SMEMBERS", p.prefix+"following:"+p.viewer()))
	if err != nil {
		return err
	}
	sort.Strings(names)
	p.Followed = names
	return nil
}

func (p *page) Follows(name string) bool {
	i := sort.SearchStrings(p.Followed, name)
	return i < len(p.Followed) && p.Followed[i] == name
}

// Merge bounded slices, never entire sorted sets. Publication sequence is
// unique across communities, so the last score makes a stable, cheap cursor.
func (p *page) following() error {
	if len(p.Followed) == 0 {
		return nil
	}
	max := "+inf"
	if raw := p.r.URL.Query().Get("before"); raw != "" {
		n, err := parseID(raw)
		if err != nil {
			return err
		}
		max = "(" + num(n)
	}
	ids, err := p.followingIDs(max)
	if err != nil {
		return err
	}
	p.Items, err = p.items(ids, p.viewer())
	p.Items = liveItems(p.Items)
	return err
}

// Release the pipeline connection before loading the stories.
func (p *page) followingIDs(max string) ([]int64, error) {
	c := p.primary.Get()
	defer c.Close()
	for _, sub := range p.Followed {
		err := c.Send("ZREVRANGEBYSCORE", p.prefix+"new:"+sub, max, "-inf", "WITHSCORES", "LIMIT", 0, feedSize+1)
		if err != nil {
			return nil, err
		}
	}
	if err := c.Flush(); err != nil {
		return nil, err
	}
	type entry struct{ id, seq int64 }
	var posts []entry
	for range p.Followed {
		records, err := redis.Int64s(c.Receive())
		if err != nil {
			return nil, err
		}
		for i := 0; i < len(records); i += 2 {
			posts = append(posts, entry{records[i], records[i+1]})
		}
	}
	sort.Slice(posts, func(i, j int) bool { return posts[i].seq > posts[j].seq })
	if len(posts) > feedSize {
		posts = posts[:feedSize]
		p.Next = "/following?before=" + num(posts[feedSize-1].seq)
	}
	ids := make([]int64, len(posts))
	for i, post := range posts {
		ids[i] = post.id
	}
	return ids, nil
}
