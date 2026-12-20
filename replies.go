package main

import (
	"net/url"

	"github.com/gomodule/redigo/redis"
)

var (
	storySubscription = script("story_subscription", "front")
	inboxUpgrade      = script("inbox_upgrade")
	activityUpgrade   = script("activity_upgrade", "front", "inbox")
	conversations     = script("conversations")
)

const (
	conversationPage = 10
	replyPreview     = 3

	// Each subscription adds a stream to the inbox merge. Bound both the
	// number of streams and the work spent skipping a reader's own posts.
	storySubscriptionLimit = 64
	replyScanBatches       = 4
)

// The envelope opens unread comment replies first. Once caught up, show
// the member's conversations. Story responses are always opt-in.
func (p *page) replies(n int64, args url.Values) error {
	show := args.Get("show")
	before := "+inf"
	if raw := args.Get("before"); raw != "" {
		seq, err := parseID(raw)
		if err != nil {
			return err
		}
		before = "(" + num(seq)
	}
	if show == "all" || show == "subscribed" {
		p.Mode = show
		if show == "subscribed" && args.Has("manage") {
			p.ManageSubscriptions = true
			ids, err := redis.Int64s(p.do("ZREVRANGE", p.prefix+"subscriptions:"+p.viewer(), (n-1)*feedSize, n*feedSize))
			if err != nil {
				return err
			}
			p.Items, err = p.items(p.paginate(ids, feedSize, n), "")
			return err
		}
		return p.storyReplies(before, n)
	}
	if show == "mentions" {
		p.Mode = "mentions"
		if n > 1 {
			return nil
		}
		ids, err := redis.Int64s(p.do("ZREVRANGEBYSCORE", p.prefix+"mentions:"+p.viewer(), before, "-inf", "LIMIT", 0, feedSize+1))
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		p.Items, err = p.items(ids[:min(feedSize, len(ids))], p.viewer())
		if err != nil {
			return err
		}
		if len(ids) > feedSize {
			p.Next = "/replies?show=mentions&before=" + num(p.Items[feedSize-1].Seq)
		}
		p.Items = liveItems(p.Items)
		return p.sources(false)
	}
	if n == 1 && (show == "" || show == "unread") {
		// Read receipts shrink the unread index. An exclusive sequence
		// cursor keeps the next page stable as the current page is read.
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
	if n > 1 {
		return nil // Redirect old numbered bookmarks to the first page.
	}
	return p.myComments(before)
}

// A subscription starts after the last committed publication. Top-level
// comments are disjoint from the reader's own inbox because authors
// already receive responses to their stories and cannot subscribe again.
func (p *page) storyReplies(before string, n int64) error {
	subs, err := redis.Int64s(p.do("ZREVRANGE", p.prefix+"subscriptions:"+p.viewer(), 0, storySubscriptionLimit-1, "WITHSCORES"))
	if err != nil {
		return err
	}
	var feeds []sequenceFeed
	if p.Mode == "all" {
		if len(subs) == 0 && before == "+inf" {
			return p.feed("replies:"+p.viewer(), n)
		}
		feeds = append(feeds, sequenceFeed{"replies:" + p.viewer(), "-inf"})
	}
	if n > 1 {
		return nil // Merged feeds use sequence cursors instead of page numbers.
	}
	for i := 0; i < len(subs); i += 2 {
		feeds = append(feeds, sequenceFeed{"responses:" + num(subs[i]), "(" + num(subs[i+1])})
	}
	// Refill after filtering. At the scan limit leave the lookahead for
	// the next request, even if none of the scanned replies were visible.
	next := "/replies?show=" + p.Mode + "&before="
	for batch := 1; len(feeds) > 0 && len(p.Items) <= feedSize; batch++ {
		entries, err := p.newestIDs(feeds, before)
		if err != nil {
			return err
		}
		if batch == replyScanBatches && len(entries) > feedSize {
			entries = entries[:feedSize]
			p.Next = next + num(entries[feedSize-1].seq)
		}
		items, err := p.items(itemIDs(entries), p.viewer())
		if err != nil {
			return err
		}
		for _, it := range items {
			if it.Status == "live" && it.Author != p.viewer() {
				p.Items = append(p.Items, it)
			}
		}
		if len(entries) <= feedSize {
			break
		}
		before = "(" + num(entries[len(entries)-1].seq)
	}
	if len(p.Items) > feedSize {
		p.Items = p.Items[:feedSize]
		p.Next = next + num(p.Items[feedSize-1].Seq)
	}
	return p.sources(false)
}

// Fetch the bounded set of parents and replies through the normal item
// loader. It checks story visibility, body shards and viewer-specific controls.
func (p *page) myComments(before string) error {
	c := p.primary.Get()
	result, err := redis.Values(conversations.Do(c, p.prefix, p.viewer(), before, conversationPage, replyPreview))
	c.Close()
	if err != nil {
		return err
	}
	var cursor int64
	var ids []int64
	var counts []int
	if _, err := redis.Scan(result, &cursor, &ids, &counts); err != nil {
		return err
	}
	if cursor > 0 {
		p.Next = "/replies?show=comments&before=" + num(cursor)
	}
	items, err := p.items(ids, p.viewer())
	if err != nil {
		return err
	}
	// The script returns each parent followed by up to replyPreview IDs.
	// Filter after splitting so a concurrent deletion cannot shift a group.
	for _, count := range counts {
		end := 1 + min(count, replyPreview)
		parent := items[0]
		parent.DirectReplies = count
		parent.Children = liveItems(items[1:end:end])
		items = items[end:]
		if parent.Status == "live" || len(parent.Children) != 0 {
			p.Items = append(p.Items, parent)
		}
	}
	return p.sources(false)
}

// Unread and All replies paginate incoming messages, not conversations.
// Group only this page's messages under the first occurrence of each parent.
func (p *page) groupReplies(byID map[int64]*item) {
	groups := p.Items[:0]
	for _, it := range p.Items {
		if it.Story() || it.Parent == it.Root {
			groups = append(groups, it)
			continue
		}
		parent := byID[it.Parent]
		if parent == nil {
			groups = append(groups, it)
			continue
		}
		if len(parent.Children) == 0 {
			parent.Source = it.Source
			groups = append(groups, parent)
		}
		it.Source = nil
		parent.Children = append(parent.Children, it)
	}
	p.Items = groups
}

// A page can mix closed threads with old but still pinned discussions.
// Check each expired story once, in one pipeline, including for its children.
func (p *page) checkReplyDeadlines(sources map[int64]*item) error {
	p.ClosedThreads = make(map[int64]bool)
	var old []*item
	for _, root := range sources {
		if !root.Story() {
			continue
		}
		if root.Status != "live" {
			p.ClosedThreads[root.ID] = true
		} else if p.Now-root.Time >= 14*86400 {
			old = append(old, root)
		}
	}
	if len(old) == 0 {
		return nil
	}
	c := p.primary.Get()
	defer c.Close()
	for _, root := range old {
		if err := c.Send("HGET", p.prefix+"pins", root.topFeed()); err != nil {
			return err
		}
	}
	if err := c.Flush(); err != nil {
		return err
	}
	for _, root := range old {
		pin, err := redis.Int64(c.Receive())
		if err != nil && err != redis.ErrNil {
			return err
		}
		p.ClosedThreads[root.ID] = pin != root.ID
	}
	return nil
}

// The no-JavaScript form must acknowledge exactly the same visible replies
// as the browser, never the older replies behind a context link.
func (p *page) UnreadIDs() []int64 {
	var ids []int64
	for _, it := range p.Items {
		if it.Unread {
			ids = append(ids, it.ID)
		}
		for _, reply := range it.Children {
			if reply.Unread {
				ids = append(ids, reply.ID)
			}
		}
	}
	return ids
}
