package main

import (
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Keep exact identities for one minute. After the cap, new sources
// share an anonymous fallback. Never attribute its traffic to a caller.
const admissionCap = 16384

type admission struct {
	sync.Mutex
	minute   int64
	sources  map[string]*bucket
	overflow bucket
	readers  map[string]*readerBudget
}

type bucket struct {
	chats, room                                     int
	requests, posts, signups, logins, votes         int
	pulses, previews, links, games, motion, streams int
}

type readerBudget struct {
	chats, room                                     int
	pulses, previews, links, games, motion, streams int
}

func (l *admission) reset(minute int64) {
	if l.sources == nil {
		l.sources = make(map[string]*bucket)
		l.readers = make(map[string]*readerBudget)
	}
	if minute > l.minute {
		l.minute = minute
		clear(l.sources)
		clear(l.readers)
		l.overflow = bucket{}
	}
}

// A daily pseudonym lets an operator temporarily block a source from a
// threshold alert. Never log the address, account, URL or request content.
func (a *app) sourceID(ip net.IP, now int64) string {
	address := ip.To4()
	if address == nil {
		address = ip[:6] // One budget for all subnets in a /48.
	}
	return a.sign("abuse-source", num(now/86400), string(address))[:20]
}

func background(r *http.Request) bool {
	switch r.URL.Path {
	case "/chat/sync", "/reading", "/visit", "/replies/read", "/edit/preview", "/miniere/poll", "/miniere/move", "/miniere/watch", "/miniere/chat":
		return r.Method == "POST"
	}
	return false
}

// Background traffic from a shared address must not use the foreground
// budget. Check both before loading a session or reaching Redis.
func (a *app) allow(source string, r *http.Request, now int64) bool {
	l := &a.limit
	l.Lock()
	l.reset(now / 60)
	b := l.sources[source]
	if b == nil {
		if len(l.sources) < admissionCap {
			b = &bucket{}
			l.sources[source] = b
		} else {
			b = &l.overflow
		}
	}
	allowed, alert := b.count(r)
	l.Unlock()
	if alert != "" && b != &l.overflow {
		log.Printf("abuse threshold=%s source=%s", alert, source)
	}
	return allowed
}

// Emit an alert once at each threshold, even if the client keeps trying.
func (b *bucket) count(r *http.Request) (bool, string) {
	if r.Method == "GET" && r.URL.Path == "/miniere/queues" {
		b.pulses++
		return threshold(b.pulses, 600, "background")
	}
	if r.URL.Path == "/chat/sync" && r.Method == "POST" || r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/chat/image/") {
		b.room++
		return threshold(b.room, 1800, "home-chat")
	}
	if background(r) {
		if r.URL.Path == "/miniere/chat" {
			b.chats++
			return threshold(b.chats, 1800, "game-chat")
		}
		if r.URL.Path == "/miniere/move" {
			b.motion++
			return threshold(b.motion, 2400, "movement")
		}
		if r.URL.Path == "/miniere/watch" {
			b.streams++
			return threshold(b.streams, 180, "game-streams")
		}
		if r.URL.Path == "/miniere/poll" {
			b.games++
			return threshold(b.games, 600, "games")
		}
		if r.URL.Path == "/edit/preview" {
			b.previews++
			return threshold(b.previews, 600, "previews")
		}
		b.pulses++
		return threshold(b.pulses, 600, "background")
	}
	b.requests++
	if b.requests > 300 || r.Method != "POST" {
		return threshold(b.requests, 300, "requests")
	}
	b.posts++
	if b.posts > 45 {
		return threshold(b.posts, 45, "posts")
	}
	switch r.URL.Path {
	case "/join":
		b.signups++
		return threshold(b.signups, 4, "signups")
	case "/login":
		b.logins++
		if b.logins == 12 {
			return true, "logins"
		}
	case "/vote":
		b.votes++
		if b.votes == 30 {
			return true, "votes"
		}
	}
	return true, ""
}

func threshold(n, limit int, reason string) (bool, string) {
	if n == limit+1 {
		return false, reason
	}
	return n <= limit, ""
}

// Preview budgets apply to new links after publication. Exhaustion leaves
// a normal link and never rejects a post. Anonymous vouchers have no viewer.
func (q *request) allowLink() bool {
	l := &q.limit
	l.Lock()
	defer l.Unlock()
	l.reset(q.Now / 60)
	b := l.sources[q.source]
	if b == nil {
		b = &l.overflow
	}
	if b.links >= 40 {
		return false
	}
	if name := q.viewer(); name != "" {
		reader := l.reader(name)
		if reader == nil || reader.links >= 12 {
			return false
		}
		reader.links++
	}
	b.links++
	return true
}

func (l *admission) reader(name string) *readerBudget {
	b := l.readers[name]
	if b == nil && len(l.readers) < admissionCap {
		b = &readerBudget{}
		l.readers[name] = b
	}
	return b
}

// Count only authenticated, CSRF-checked signals against a reader.
func (a *app) allowReader(name, path string, now int64) bool {
	l := &a.limit
	l.Lock()
	defer l.Unlock()
	l.reset(now / 60)
	b := l.reader(name)
	if b == nil {
		return false
	}
	if path == "/chat/sync" {
		b.room++
		return b.room <= 180
	}
	if path == "/miniere/move" {
		b.motion++
		return b.motion <= 900
	}
	if path == "/miniere/chat" {
		b.chats++
		return b.chats <= 180
	}
	if path == "/miniere/watch" {
		b.streams++
		return b.streams <= 20
	}
	if path == "/miniere/poll" {
		b.games++
		return b.games <= 120
	}
	if path == "/edit/preview" {
		b.previews++
		return b.previews <= 180
	}
	b.pulses++
	return b.pulses <= 60
}

// Each expensive route has its own queue. A burst can wait briefly
// without taking slots from the general request pool.
type requestGate struct {
	slots, waiters chan struct{}
}

func newRequestGate(active, queued int) requestGate {
	return requestGate{slots: make(chan struct{}, active), waiters: make(chan struct{}, queued)}
}

func (g requestGate) release() { <-g.slots }

func (g requestGate) acquire(r *http.Request) bool {
	select {
	case g.slots <- struct{}{}:
		return true
	default:
	}
	select {
	case g.waiters <- struct{}{}:
		defer func() { <-g.waiters }()
	default:
		return false
	}
	timer := time.NewTimer(250 * time.Millisecond)
	defer timer.Stop()
	select {
	case g.slots <- struct{}{}:
		return true
	case <-timer.C:
	case <-r.Context().Done():
	}
	return false
}
