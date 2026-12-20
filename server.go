package main

import (
	"fmt"
	"runtime"
	"runtime/metrics"
	"time"

	"github.com/gomodule/redigo/redis"
)

type serverInfo struct {
	Users, Communities, Proposals int64
	Stories, Comments, Reviews    int64
	Memory                        *redisMemory
	Load, Uptime, Heap            string
	CPUs, Goroutines, Queued      int
	Cache                         cacheReport
}

type redisMemory struct {
	Used, Peak, Dataset string
}

type cacheRow struct {
	Name string
	cacheStats
}

type cacheReport struct {
	Rows          [3]cacheRow
	Total         cacheStats
	Pages, Limit  int
	Space, Budget string
}

func (s cacheStats) Requests() uint64 {
	return s.Hits + s.Cold + s.Expired + s.Changed
}

func (s cacheStats) Rate() string {
	if s.Requests() == 0 {
		return "—"
	}
	return fmt.Sprintf("%.1f%%", 100*float64(s.Hits)/float64(s.Requests()))
}

func memorySize(bytes uint64) string {
	if bytes < 1<<20 {
		return fmt.Sprintf("%.1f KiB", float64(bytes)/(1<<10))
	}
	return fmt.Sprintf("%.1f MiB", float64(bytes)/(1<<20))
}

func (pc *pageCache) report() cacheReport {
	pc.Lock()
	r := cacheReport{
		Rows: [3]cacheRow{
			{"Listings", pc.listings},
			{"Discussions", pc.discussions},
			{"RSS", pc.rss},
		},
		Pages: len(pc.pages), Limit: cacheLimit,
	}
	size := pc.size
	pc.Unlock()
	r.Space, r.Budget = memorySize(uint64(size)), memorySize(cacheBudget)
	for _, s := range r.Rows {
		r.Total.Hits += s.Hits
		r.Total.Cold += s.Cold
		r.Total.Expired += s.Expired
		r.Total.Changed += s.Changed
	}
	return r
}

// Read only existing index sizes. A separate MEMORY STATS permission is
// optional. Never put the raw Redis response or an ACL error in the page.
func (s *store) serverCounts(info *serverInfo) error {
	c := s.primary.Get()
	defer c.Close()
	for _, name := range []string{"members", "subs", "proposals", "new", "comments", "check"} {
		if err := c.Send("ZCARD", s.prefix+name); err != nil {
			return err
		}
	}
	if err := c.Send("MEMORY", "STATS"); err != nil {
		return err
	}
	replies, err := redis.Values(c.Do(""))
	if err != nil {
		return err
	}
	rest, err := redis.Scan(replies, &info.Users, &info.Communities, &info.Proposals,
		&info.Stories, &info.Comments, &info.Reviews)
	if err != nil {
		return err
	}
	if fields, err := redis.Values(rest[0], nil); err == nil {
		info.Memory = readMemory(fields)
	}
	return nil
}

// Some Redis versions include nested per-database details. Only these
// three integer values describe the entire primary.
func readMemory(fields []any) *redisMemory {
	var m redisMemory
	for i := 0; i+1 < len(fields); i += 2 {
		key, _ := redis.String(fields[i], nil)
		var dest *string
		switch key {
		case "total.allocated":
			dest = &m.Used
		case "peak.allocated":
			dest = &m.Peak
		case "dataset.bytes":
			dest = &m.Dataset
		default:
			continue
		}
		n, err := redis.Uint64(fields[i+1], nil)
		if err != nil {
			return nil
		}
		*dest = memorySize(n)
	}
	if m.Used == "" || m.Peak == "" || m.Dataset == "" {
		return nil
	}
	return &m
}

func (p *page) serverInfo() error {
	if !p.User.CanModerate("") {
		return missing()
	}
	info := &serverInfo{}
	if err := p.serverCounts(info); err != nil {
		return err
	}
	// Collect these only when the page is opened. No polling, history
	// or per-request writes to Redis.
	samples := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(samples)
	info.Heap = memorySize(samples[0].Value.Uint64())
	info.CPUs, info.Load = runtime.NumCPU(), systemLoad()
	info.Goroutines = runtime.NumGoroutine()
	info.Queued = len(p.threads.waiters)
	info.Uptime = time.Since(p.started).Truncate(time.Second).String()
	info.Cache = p.cache.report()
	p.View, p.Title, p.Server = "server", p.lang.text("title.server_info"), info
	return nil
}
