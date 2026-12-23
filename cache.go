package main

import (
	"bytes"
	"strings"
	"sync"

	"github.com/gomodule/redigo/redis"
)

const (
	maxCachedPage = 4 << 20
	cacheBudget   = 16 << 20
	cacheLimit    = 64
	cacheTTL      = 5
)

// A path has at most one resident copy. The revisions belong to the start
// of the read, even if another worker edits the page while we render it.
type revision struct {
	global, local, titles int64
	language, zone        string
}

type cacheRead struct {
	path   string
	rev    revision
	miss   cacheMiss
	linked bool
}

type cacheMiss uint8

const (
	coldMiss cacheMiss = iota
	expiredMiss
	changedMiss
)

type cacheEntry struct {
	body   []byte
	until  int64
	rev    revision
	linked bool
}

type pageCache struct {
	sync.Mutex
	pages                      map[string]cacheEntry
	size                       int
	listings, discussions, rss cacheStats
}

type cacheStats struct {
	Hits, Cold, Expired, Changed uint64
}

func (pc *pageCache) stats(path string) *cacheStats {
	switch {
	case strings.HasSuffix(path, "/rss"):
		return &pc.rss
	case strings.HasPrefix(path, "/item/"):
		return &pc.discussions
	default:
		return &pc.listings
	}
}

// Use the Redis feed name for HTML and its RSS counterpart. Community
// HTML carries extra information and stays outside the guest cache.
func guestIndex(path string) string {
	switch path {
	case "/":
		return "top"
	case "/new", "/comments":
		return path[1:]
	}
	if strings.HasPrefix(path, "/item/") {
		if id, err := parseStoryPath(path); err == nil {
			return "thread:" + num(id)
		}
	}
	return ""
}

// Pipeline the block check and both revisions in one round trip. A missing
// counter starts at zero. A Redis error must never let us serve old content.
func (q *request) checkAccess(index string) error {
	c := q.primary.Get()
	defer c.Close()
	key := q.prefix + "blocked:" + q.source
	if err := c.Send("EXISTS", key); err != nil {
		return err
	}
	// Read the revision first and include both settings in the cache key
	// in case a founder changes them during the pipeline. Use only GETs
	// supported by the existing Redis ACL.
	for _, key := range []string{"revision", "language", "timezone", "day-shift"} {
		if err := c.Send("GET", q.prefix+key); err != nil {
			return err
		}
	}
	if index != "" {
		if err := c.Send("GET", q.prefix+"title-revision"); err != nil {
			return err
		}
		hash, field := q.prefix+"feed-revisions", index
		if id, ok := strings.CutPrefix(index, "thread:"); ok {
			hash, field = q.prefix+"i:"+id, "rev"
		}
		if err := c.Send("HGET", hash, field); err != nil {
			return err
		}
	}
	values, err := redis.Values(c.Do(""))
	if err != nil {
		return err
	}
	var blocked bool
	rest, err := redis.Scan(values, &blocked, &q.public.rev.global, &q.public.rev.language, &q.public.rev.zone, &q.dayShift)
	if err != nil {
		return err
	}
	q.lang = locale(q.public.rev.language)
	if q.zone, err = q.locationFor(q.public.rev.zone); err != nil {
		return err
	}
	q.w.Header().Set("Content-Language", q.lang.code())
	if index != "" {
		if _, err = redis.Scan(rest, &q.public.rev.titles, &q.public.rev.local); err != nil {
			return err
		}
		q.public.path = q.r.URL.Path
	}
	if blocked {
		return &problem{429, "This network is temporarily rate limited."}
	}
	return nil
}

func (pc *pageCache) lookup(read *cacheRead, now int64) []byte {
	pc.Lock()
	defer pc.Unlock()
	entry, ok := pc.pages[read.path]
	switch {
	case !ok:
		read.miss = coldMiss
	case entry.until <= now:
		read.miss = expiredMiss
	// Only pages with linked titles or shared icons depend on this counter.
	case entry.rev.global != read.rev.global || entry.rev.local != read.rev.local ||
		entry.rev.language != read.rev.language || entry.rev.zone != read.rev.zone ||
		entry.linked && entry.rev.titles != read.rev.titles:
		read.miss = changedMiss
	default:
		pc.stats(read.path).Hits++
		return entry.body
	}
	return nil
}

// Count misses only for successful, cacheable responses. In particular,
// redirects from numeric IDs or obsolete slugs do not skew the hit rate.
func (pc *pageCache) put(read cacheRead, now int64, body []byte) {
	if len(body) > maxCachedPage {
		return
	}
	// The renderer reuses its buffer. Keep an immutable, right-sized copy.
	body = bytes.Clone(body)
	pc.Lock()
	defer pc.Unlock()
	if pc.pages == nil {
		pc.pages = make(map[string]cacheEntry)
	}
	path, rev := read.path, read.rev
	stats := pc.stats(path)
	switch read.miss {
	case coldMiss:
		stats.Cold++
	case expiredMiss:
		stats.Expired++
	case changedMiss:
		stats.Changed++
	}
	if old, ok := pc.pages[path]; ok {
		// A slower request must not displace a newer render.
		if old.until > now && (old.rev.global > rev.global || old.rev.local > rev.local || old.rev.titles > rev.titles ||
			(old.rev == rev && old.until >= now+cacheTTL)) {
			return
		}
		delete(pc.pages, path)
		pc.size -= len(old.body)
	}
	for key, entry := range pc.pages {
		if entry.until <= now || len(pc.pages) >= cacheLimit || pc.size+len(body) > cacheBudget {
			delete(pc.pages, key)
			pc.size -= len(entry.body)
		}
	}
	pc.pages[path] = cacheEntry{body, now + cacheTTL, rev, read.linked}
	pc.size += len(body)
}
